package mail

import (
	"bytes"
	"context"
	"encoding/json/jsontext"
	jsonv2 "encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"strings"

	"github.com/google/uuid"

	"pressprout/internal/storage"
)

const (
	maxRoutesBytes       = 256 << 10
	maxRouteConnections  = 64
	maxSenderRoutes      = 512
	maxPasswordFileBytes = 1026
)

var errInvalidRoutes = errors.New("invalid mail routes configuration")

// Routes holds the validated configuration for a worker.
type Routes struct {
	defaultKey  string
	connections map[string]namedConnection
	senders     map[string]string
}

type namedConnection struct {
	transport claimTransport
	fallback  string
}

type claimTransport interface {
	send(context.Context, storage.MailClaim, func(context.Context) error) (outcome, error)
}

type routeSettings struct {
	Version     int                           `json:"version"`
	Default     string                        `json:"default"`
	Fallback    *string                       `json:"fallback"`
	Connections map[string]connectionSettings `json:"connections"`
	Senders     map[string]string             `json:"senders"`
}

type connectionSettings struct {
	Transport           *string `json:"transport"`
	TokenFile           *string `json:"token_file"`
	MessageStream       *string `json:"message_stream"`
	Address             string  `json:"address"`
	Mode                *string `json:"mode"`
	Username            string  `json:"username"`
	PasswordFile        string  `json:"password_file"`
	AllowLocalPlaintext bool    `json:"allow_local_plaintext"`
	UseFallback         bool    `json:"use_fallback"`
	FromAddress         *string `json:"from_address"`
	MatchReturnPath     bool    `json:"match_return_path"`
}

// LoadRoutes reads mail routes and secret files without connecting.
func LoadRoutes(path string) (*Routes, error) {
	return LoadRoutesWithRecoveryKey(path, nil)
}

// LoadRoutesWithRecoveryKey configures every eligible relay to open recovery mail.
func LoadRoutesWithRecoveryKey(path string, recoveryKey *RecoveryKey) (*Routes, error) {
	data, err := readRouteFile(path, maxRoutesBytes)
	if err != nil {
		return nil, errors.New("read mail routes file")
	}
	var settings routeSettings
	if !validRouteDocument(data) || jsonv2.Unmarshal(data, &settings, jsonv2.RejectUnknownMembers(true)) != nil {
		return nil, errors.New("mail routes require a JSON object with recognized, unique, non-null settings")
	}
	if settings.Version != 1 {
		return nil, errors.New("mail routes require configuration version 1")
	}
	connections := settings.Connections
	if len(connections) == 0 || len(connections) > maxRouteConnections || len(settings.Senders) > maxSenderRoutes {
		return nil, fmt.Errorf("configure 1 to %d mail connections and at most %d sender routes", maxRouteConnections, maxSenderRoutes)
	}
	if !routeReference(connections, settings.Default) {
		return nil, errors.New("default mail connection does not name a configured connection")
	}
	var fallbackKey string
	if settings.Fallback != nil {
		fallbackKey = *settings.Fallback
		if fallbackKey == settings.Default || !routeReference(connections, fallbackKey) {
			return nil, errors.New("mail fallback must name a configured connection distinct from the default")
		}
	}
	senders := make(map[string]string, len(settings.Senders))
	for sender, key := range settings.Senders {
		normalized := normalizeSender(sender)
		if normalized == "" || senders[normalized] != "" || !routeReference(connections, key) {
			return nil, errors.New("each sender route requires a unique bare mailbox and a configured connection")
		}
		senders[normalized] = key
	}
	routes := &Routes{
		defaultKey: settings.Default, connections: make(map[string]namedConnection, len(connections)), senders: senders,
	}
	for key, config := range connections {
		if !storage.ValidMailConnectionKey(key) {
			return nil, errors.New("invalid mail connection key")
		}
		transport, err := config.transport(filepath.Dir(path), recoveryKey)
		if err != nil {
			// This key is also recorded in redacted delivery history. Keep hostnames,
			// usernames, credential paths and passwords out of configuration errors.
			return nil, fmt.Errorf("mail connection %q: %w", key, err)
		}
		connection := namedConnection{transport: transport}
		if config.UseFallback && (fallbackKey == "" || key == fallbackKey) {
			return nil, fmt.Errorf("mail connection %q needs a separate configured fallback", key)
		}
		if key == settings.Default || config.UseFallback {
			connection.fallback = fallbackKey
		}
		routes.connections[key] = connection
	}
	return routes, nil
}

func (c connectionSettings) transport(dir string, recoveryKey *RecoveryKey) (claimTransport, error) {
	if c.Transport != nil && *c.Transport == "postmark" {
		return c.postmark(dir, recoveryKey)
	}
	if c.Transport != nil && *c.Transport != "smtp" || c.TokenFile != nil || c.MessageStream != nil {
		return nil, errInvalidRoutes
	}
	if !validRouteHost(c.Address) {
		return nil, errors.New("configure a valid SMTP host and port")
	}
	mode := "starttls"
	if c.Mode != nil {
		mode = *c.Mode
	}
	if (c.Username == "") != (c.PasswordFile == "") {
		return nil, errInvalidRoutes
	}
	var password string
	if c.PasswordFile != "" {
		path := c.PasswordFile
		if !oneLine(path, 4096) {
			return nil, errInvalidRoutes
		}
		if !filepath.IsAbs(path) {
			path = filepath.Join(dir, path)
		}
		data, err := readRouteFile(path, maxPasswordFileBytes)
		if err != nil {
			return nil, errors.New("read SMTP password file")
		}
		password = strings.TrimSuffix(strings.TrimSuffix(string(data), "\n"), "\r")
	}
	var from string
	if c.FromAddress != nil {
		from = *c.FromAddress
		if from == "" {
			return nil, errInvalidRoutes
		}
	}
	return NewSMTP(SMTPConfig{
		Address: c.Address, Mode: mode, Username: c.Username, Password: password,
		AllowLocalPlaintext: c.AllowLocalPlaintext, FromAddress: from, MatchReturnPath: c.MatchReturnPath,
		RecoveryKey: recoveryKey,
	})
}

func (c connectionSettings) postmark(dir string, recoveryKey *RecoveryKey) (*postmarkTransport, error) {
	if c.TokenFile == nil || c.Address != "" || c.Mode != nil || c.Username != "" ||
		c.PasswordFile != "" || c.AllowLocalPlaintext || c.MatchReturnPath {
		return nil, errInvalidRoutes
	}
	path := *c.TokenFile
	if !oneLine(path, 4096) {
		return nil, errInvalidRoutes
	}
	if !filepath.IsAbs(path) {
		path = filepath.Join(dir, path)
	}
	data, err := readRouteFile(path, maxPasswordFileBytes)
	if err != nil {
		return nil, errors.New("read Postmark token file")
	}
	token := strings.TrimSuffix(strings.TrimSuffix(string(data), "\n"), "\r")
	stream := "outbound"
	if c.MessageStream != nil {
		stream = *c.MessageStream
	}
	from := ""
	if c.FromAddress != nil {
		from = *c.FromAddress
		if !storage.ValidMailAddress(from) {
			return nil, errInvalidRoutes
		}
	}
	return newPostmarkTransport(token, stream, from, recoveryKey)
}

func readRouteFile(path string, limit int64) ([]byte, error) {
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() {
		return nil, errInvalidRoutes
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, errInvalidRoutes
	}
	return data, nil
}

// Optional settings may be omitted. Reject explicit nulls before decoding:
// a misspelled or cleared credential must never turn authentication off.
func validRouteDocument(data []byte) bool {
	decoder := jsontext.NewDecoder(bytes.NewReader(data))
	for {
		token, err := decoder.ReadToken()
		if err != nil {
			return errors.Is(err, io.EOF)
		}
		if token.Kind() == 'n' {
			return false
		}
	}
}

func routeReference(connections map[string]connectionSettings, key string) bool {
	_, exists := connections[key]
	return exists && storage.ValidMailConnectionKey(key)
}

func validRouteHost(address string) bool {
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		return false
	}
	if addr, err := netip.ParseAddr(host); err == nil {
		return addr.Zone() == ""
	}
	for _, label := range strings.Split(strings.TrimSuffix(host, "."), ".") {
		if len(label) == 0 || len(label) > 63 || strings.HasPrefix(label, "-") || strings.HasSuffix(label, "-") {
			return false
		}
		for _, c := range label {
			if !((c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '-') {
				return false
			}
		}
	}
	return true
}

func normalizeSender(sender string) string {
	if !storage.ValidMailAddress(sender) {
		return ""
	}
	separator := strings.LastIndexByte(sender, '@')
	return sender[:separator+1] + strings.ToLower(sender[separator+1:])
}

// Route reports the connection keys for a valid envelope sender.
func (r *Routes) Route(from string) (primary, fallback string) {
	sender := normalizeSender(from)
	if sender == "" {
		return "", ""
	}
	primary = r.senders[sender]
	if primary == "" {
		primary = r.defaultKey
	}
	return primary, r.connections[primary].fallback
}

func (r *Routes) connectionKey(from string, attemptInCycle int) string {
	primary, fallback := r.Route(from)
	if attemptInCycle > 1 && fallback != "" {
		return fallback
	}
	return primary
}

// RunNext selects a single transport for the leased attempt.
func (r *Routes) RunNext(ctx context.Context, store *storage.Store, siteID, mailID uuid.UUID) (storage.MailStatus, error) {
	claim, err := store.ClaimMailWithRoute(ctx, siteID, mailID, r.connectionKey)
	if err != nil || claim.State != "leased" {
		return claim.MailStatus, err
	}
	return deliverMail(ctx, store, claim, r.connections[claim.ConnectionKey].transport.send)
}
