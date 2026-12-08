package mail

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"net/smtp"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// ProbeRequest describes one mail connection to test without saving or sending a message.
type ProbeRequest struct {
	Transport           string `json:"transport"`
	Address             string `json:"address"`
	Mode                string `json:"mode"`
	Username            string `json:"username"`
	PasswordFile        string `json:"password_file"`
	AllowLocalPlaintext bool   `json:"allow_local_plaintext"`
	TokenFile           string `json:"token_file"`
	Region              string `json:"region"`
	Domain              string `json:"domain"`
}

// ProbeResult reports the outcome of a bounded connection check without exposing secrets.
type ProbeResult struct {
	OK     bool   `json:"ok"`
	Stage  string `json:"stage"`
	Detail string `json:"detail"`
}

// TestConnection performs a bounded live check (dial, TLS/STARTTLS, and optional SMTP AUTH)
// for SMTP connections, or validates credential file availability and settings for HTTP APIs.
func TestConnection(ctx context.Context, req ProbeRequest) ProbeResult {
	transport := strings.TrimSpace(req.Transport)
	if transport == "" {
		transport = "smtp"
	}
	switch transport {
	case "smtp":
		return probeSMTP(ctx, req)
	case "postmark", "mailgun", "sendgrid":
		return probeAPIToken(transport, req)
	case "ses":
		if strings.TrimSpace(req.Region) == "" {
			return ProbeResult{OK: false, Stage: "config", Detail: "Enter an AWS region such as us-east-1."}
		}
		return ProbeResult{OK: true, Stage: "config", Detail: "AWS SES settings look valid. Workers use deployment AWS credentials when delivering."}
	default:
		return ProbeResult{OK: false, Stage: "config", Detail: "Unsupported mail transport."}
	}
}

func probeAPIToken(transport string, req ProbeRequest) ProbeResult {
	tokenPath := strings.TrimSpace(req.TokenFile)
	if tokenPath == "" || !filepath.IsAbs(tokenPath) {
		return ProbeResult{OK: false, Stage: "credentials", Detail: "Token file must be an absolute path on the server."}
	}
	if transport == "mailgun" && (strings.TrimSpace(req.Region) == "" || strings.TrimSpace(req.Domain) == "") {
		return ProbeResult{OK: false, Stage: "config", Detail: "Mailgun requires both a region and a sending domain."}
	}
	if transport == "sendgrid" && strings.TrimSpace(req.Region) == "" {
		return ProbeResult{OK: false, Stage: "config", Detail: "SendGrid requires a region."}
	}
	data, err := readBoundedSecret(tokenPath)
	if err != nil {
		return ProbeResult{OK: false, Stage: "credentials", Detail: "Could not read a non-empty token from the configured file on this server."}
	}
	if len(data) == 0 {
		return ProbeResult{OK: false, Stage: "credentials", Detail: "The configured token file is empty."}
	}
	return ProbeResult{OK: true, Stage: "credentials", Detail: fmt.Sprintf("%s settings and server token file are ready.", strings.ToUpper(transport[:1])+transport[1:])}
}

func probeSMTP(ctx context.Context, req ProbeRequest) ProbeResult {
	addr := strings.TrimSpace(req.Address)
	host, port, err := net.SplitHostPort(addr)
	if err != nil || host == "" || port == "" {
		return ProbeResult{OK: false, Stage: "config", Detail: "Enter the SMTP server as host:port (for example smtp.gmail.com:587)."}
	}
	mode := strings.TrimSpace(req.Mode)
	if mode == "" {
		mode = "starttls"
	}
	if mode != "starttls" && mode != "implicit" && mode != "plain" {
		return ProbeResult{OK: false, Stage: "config", Detail: "SMTP mode must be starttls, implicit, or plain."}
	}
	user := strings.TrimSpace(req.Username)
	passFile := strings.TrimSpace(req.PasswordFile)
	if (user == "") != (passFile == "") {
		return ProbeResult{OK: false, Stage: "credentials", Detail: "Provide both username and password file, or leave both empty."}
	}
	if mode == "plain" && (!req.AllowLocalPlaintext || user != "") {
		return ProbeResult{OK: false, Stage: "config", Detail: "Plaintext SMTP is allowed only for local loopback sinks without authentication."}
	}
	var password string
	if passFile != "" {
		if !filepath.IsAbs(passFile) {
			return ProbeResult{OK: false, Stage: "credentials", Detail: "Password file must be an absolute path on the server."}
		}
		secret, err := readBoundedSecret(passFile)
		if err != nil || secret == "" {
			return ProbeResult{OK: false, Stage: "credentials", Detail: "Could not read a non-empty password from the configured file on this server."}
		}
		password = secret
	}

	probeCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	dialer := &net.Dialer{Timeout: 6 * time.Second}
	var conn net.Conn
	tlsConfig := &tls.Config{ServerName: host, MinVersion: tls.VersionTLS12}
	if mode == "implicit" {
		tlsDialer := &tls.Dialer{NetDialer: dialer, Config: tlsConfig}
		conn, err = tlsDialer.DialContext(probeCtx, "tcp", addr)
	} else {
		conn, err = dialer.DialContext(probeCtx, "tcp", addr)
	}
	if err != nil {
		return ProbeResult{OK: false, Stage: "dial", Detail: "Could not connect to the SMTP server. Check the host, port, firewall, and TLS mode."}
	}
	if deadline, ok := probeCtx.Deadline(); ok {
		_ = conn.SetDeadline(deadline)
	}
	client, err := smtp.NewClient(conn, host)
	if err != nil {
		_ = conn.Close()
		return ProbeResult{OK: false, Stage: "greeting", Detail: "Connected, but the server did not return a valid SMTP greeting."}
	}
	defer func() { _ = client.Close() }()

	if mode == "starttls" {
		ok, _ := client.Extension("STARTTLS")
		if !ok {
			return ProbeResult{OK: false, Stage: "tls", Detail: "The SMTP server does not advertise STARTTLS on this port."}
		}
		if err := client.StartTLS(tlsConfig); err != nil {
			return ProbeResult{OK: false, Stage: "tls", Detail: "STARTTLS negotiation failed. Verify the server certificate and TLS mode."}
		}
	}
	if user != "" {
		auth := smtp.PlainAuth("", user, password, host)
		if err := client.Auth(auth); err != nil {
			return ProbeResult{OK: false, Stage: "auth", Detail: "Connected with TLS, but SMTP authentication was rejected. Check username and password/app-password."}
		}
	}
	_ = client.Quit()
	if user != "" {
		return ProbeResult{OK: true, Stage: "auth", Detail: "Connected, verified TLS, and authenticated with the SMTP server."}
	}
	return ProbeResult{OK: true, Stage: "tls", Detail: "Connected to the SMTP server successfully."}
}

func readBoundedSecret(path string) (string, error) {
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() > maxPasswordFileBytes {
		return "", errors.New("invalid secret file")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	return strings.TrimRight(string(data), "\r\n"), nil
}
