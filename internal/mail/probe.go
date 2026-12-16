package mail

import (
	"context"
	"crypto/tls"
	"fmt"
	"net"
	"net/smtp"
	"strconv"
	"strings"
	"time"

	"github.com/RCooLeR/Pressprout/internal/outboundhttp"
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

// TestConnection performs a bounded live check (dial and TLS/STARTTLS)
// for SMTP connections, or validates credential file availability and settings for HTTP APIs.
func TestConnection(ctx context.Context, req ProbeRequest, secretsDir string) ProbeResult {
	transport := strings.TrimSpace(req.Transport)
	if transport == "" {
		transport = "smtp"
	}
	switch transport {
	case "smtp":
		return probeSMTP(ctx, req, secretsDir)
	case "postmark", "mailgun", "sendgrid":
		return probeAPIToken(transport, req, routeSource{secretsDir: secretsDir, readFiles: true})
	case "ses":
		if strings.TrimSpace(req.Region) == "" {
			return ProbeResult{OK: false, Stage: "config", Detail: "Enter an AWS region such as us-east-1."}
		}
		return ProbeResult{OK: true, Stage: "config", Detail: "AWS SES settings look valid. Workers use deployment AWS credentials when delivering."}
	default:
		return ProbeResult{OK: false, Stage: "config", Detail: "Unsupported mail transport."}
	}
}

func probeAPIToken(transport string, req ProbeRequest, src routeSource) ProbeResult {
	if transport == "mailgun" && (strings.TrimSpace(req.Region) == "" || strings.TrimSpace(req.Domain) == "") {
		return ProbeResult{OK: false, Stage: "config", Detail: "Mailgun requires both a region and a sending domain."}
	}
	if transport == "sendgrid" && strings.TrimSpace(req.Region) == "" {
		return ProbeResult{OK: false, Stage: "config", Detail: "SendGrid requires a region."}
	}
	token, err := src.secret(strings.TrimSpace(req.TokenFile), "token file")
	if err != nil || !oneLine(token, 1024) {
		return ProbeResult{OK: false, Stage: "credentials", Detail: "Choose a valid token file in the configured mail secrets directory."}
	}
	return ProbeResult{OK: true, Stage: "credentials", Detail: fmt.Sprintf("%s settings and server token file are ready.", strings.ToUpper(transport[:1])+transport[1:])}
}

func probeSMTP(ctx context.Context, req ProbeRequest, secretsDir string) ProbeResult {
	addr := strings.TrimSpace(req.Address)
	host, port, err := net.SplitHostPort(addr)
	number, portErr := strconv.ParseUint(port, 10, 16)
	if err != nil || portErr != nil || number == 0 || !validRouteHost(addr) || outboundhttp.ValidatePublicHost(host) != nil {
		return ProbeResult{OK: false, Stage: "config", Detail: "Enter a public SMTP server as host:port (for example smtp.gmail.com:587)."}
	}
	mode := strings.TrimSpace(req.Mode)
	if mode == "" {
		mode = "starttls"
	}
	if mode != "starttls" && mode != "implicit" {
		return ProbeResult{OK: false, Stage: "config", Detail: "Connection tests require STARTTLS or implicit TLS."}
	}
	user := strings.TrimSpace(req.Username)
	passFile := strings.TrimSpace(req.PasswordFile)
	if (user == "") != (passFile == "") {
		return ProbeResult{OK: false, Stage: "credentials", Detail: "Provide both username and password file, or leave both empty."}
	}
	// The caller chooses the peer. Only check the reference syntax, never read
	// a managed password or offer SMTP AUTH to a probe destination.
	if passFile != "" {
		src := routeSource{secretsDir: secretsDir}
		if _, err := src.secret(passFile, "SMTP password file"); err != nil {
			return ProbeResult{OK: false, Stage: "credentials", Detail: "Choose a valid password file in the configured mail secrets directory."}
		}
	}

	probeCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	dialer := outboundhttp.NewPublicDialer(6 * time.Second)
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
	_ = client.Quit()
	return ProbeResult{OK: true, Stage: "tls", Detail: "Connected and verified TLS. SMTP credentials were not tested."}
}
