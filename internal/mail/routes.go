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
	"regexp"
	"strings"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/storage"
)

const (
	maxRoutesBytes       = 256 << 10
	maxRouteConnections  = 64
	maxSenderRoutes      = 512
	maxPasswordFileBytes = 1026
)

var errInvalidRoutes = errors.New("invalid mail routes configuration")

var managedSecretKeyPattern = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,47}$`)

// ValidManagedSecretKey identifies a single mail credential in the private directory.
func ValidManagedSecretKey(key string) bool {
	return managedSecretKeyPattern.MatchString(key) && filepath.IsLocal(key)
}

// Routes holds the validated configuration for a worker.
type Routes struct {
	defaultKey  string
	connections map[string]namedConnection
	senders     map[string]string
	// site is true for routes built from the site's stored document.
	site bool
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
	EventServerID       *int64  `json:"event_server_id"`
	Region              *string `json:"region"`
	Domain              *string `json:"domain"`
	ConfigurationSet    *string `json:"configuration_set"`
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
	return buildRoutes(data, routeSource{dir: filepath.Dir(path), readFiles: true}, recoveryKey)
}

// LoadSiteRoutes rechecks stored references against the worker's own secrets directory.
func LoadSiteRoutes(document []byte, secretsDir string, recoveryKey *RecoveryKey) (*Routes, error) {
	routes, err := buildRoutes(document, routeSource{secretsDir: secretsDir, readFiles: true}, recoveryKey)
	if err == nil {
		routes.site = true
	}
	return routes, err
}

// RoutesReferenceFile checks every connection, including inactive backups.
func RoutesReferenceFile(document []byte, path string) (bool, error) {
	if len(document) == 0 {
		return false, nil
	}
	var settings routeSettings
	if err := jsonv2.Unmarshal(document, &settings, jsonv2.RejectUnknownMembers(true)); err != nil {
		return false, err
	}
	for _, c := range settings.Connections {
		if filepath.Clean(c.PasswordFile) == path || c.TokenFile != nil && filepath.Clean(*c.TokenFile) == path {
			return true, nil
		}
	}
	return false, nil
}

// ValidateRoutesDocument checks the site's settings and credential references without reading files.
func ValidateRoutesDocument(document []byte, secretsDir string) error {
	if len(document) > maxRoutesBytes {
		return errors.New("mail routes are limited to 256 KiB")
	}
	_, err := buildRoutes(document, routeSource{secretsDir: secretsDir}, nil)
	return err
}

// Only deployment-supplied routes have a file directory. Site documents and
// connection tests can select credentials only from the configured mail directory.
type routeSource struct {
	dir, secretsDir string
	readFiles       bool
}

func buildRoutes(data []byte, src routeSource, recoveryKey *RecoveryKey) (*Routes, error) {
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
	if settings.Fallback != nil && *settings.Fallback != "" {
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
		transport, err := config.transport(src, recoveryKey)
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

func (c connectionSettings) transport(src routeSource, recoveryKey *RecoveryKey) (claimTransport, error) {
	if c.Transport != nil && *c.Transport == "sendgrid" {
		return c.sendgrid(src, recoveryKey)
	}
	if c.Transport != nil && *c.Transport == "mailgun" {
		return c.mailgun(src, recoveryKey)
	}
	if c.Transport != nil && *c.Transport == "ses" {
		return c.ses(recoveryKey)
	}
	if c.Transport != nil && *c.Transport == "postmark" {
		return c.postmark(src, recoveryKey)
	}
	if c.Transport != nil && *c.Transport != "smtp" || c.TokenFile != nil || c.MessageStream != nil || c.EventServerID != nil || c.Region != nil || c.Domain != nil || c.ConfigurationSet != nil {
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
		secret, err := src.secret(c.PasswordFile, "SMTP password file")
		if err != nil {
			return nil, err
		}
		password = secret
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

func (c connectionSettings) postmark(src routeSource, recoveryKey *RecoveryKey) (*postmarkTransport, error) {
	if c.TokenFile == nil || c.Region != nil || c.Domain != nil || c.ConfigurationSet != nil || c.Address != "" || c.Mode != nil || c.Username != "" ||
		c.PasswordFile != "" || c.AllowLocalPlaintext || c.MatchReturnPath {
		return nil, errInvalidRoutes
	}
	token, err := src.secret(*c.TokenFile, "Postmark token file")
	if err != nil {
		return nil, err
	}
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
	transport, err := newPostmarkTransport(token, stream, from, recoveryKey)
	if err != nil {
		return nil, err
	}
	if c.EventServerID != nil {
		if *c.EventServerID <= 0 {
			return nil, errInvalidRoutes
		}
		transport.eventServerID = *c.EventServerID
	}
	return transport, nil
}

// validationSecret stands in for a credential while a document is only
// validated; it passes the transports' own credential syntax checks.
const validationSecret = "file-reference"

// secret reads a credential file the routes reference. While validating, it
// only checks the reference.
func (src routeSource) secret(path, what string) (string, error) {
	if !oneLine(path, 4096) {
		return "", errInvalidRoutes
	}
	name := filepath.Base(path)
	if src.dir == "" {
		if !filepath.IsAbs(src.secretsDir) || !ValidManagedSecretKey(name) || path != filepath.Join(src.secretsDir, name) {
			return "", fmt.Errorf("the %s must name a credential in --mail-secrets-dir", what)
		}
	} else if !absoluteReference(path) {
		path = filepath.Join(src.dir, path)
	}
	if !src.readFiles {
		return validationSecret, nil
	}
	var data []byte
	var err error
	if src.dir == "" {
		data, err = readManagedSecret(src.secretsDir, name)
	} else {
		data, err = readRouteFile(path, maxPasswordFileBytes)
	}
	if err != nil {
		return "", fmt.Errorf("read %s", what)
	}
	secret := strings.TrimSuffix(strings.TrimSuffix(string(data), "\n"), "\r")
	clear(data)
	return secret, nil
}

func readManagedSecret(dir, name string) ([]byte, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	info, err := root.Lstat(name)
	if err != nil || !info.Mode().IsRegular() {
		return nil, errInvalidRoutes
	}
	file, err := root.Open(name)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	return readRouteData(file, maxPasswordFileBytes)
}

// absoluteReference accepts absolute paths of any worker host, whatever the
// server's own system: /run/secrets/smtp, C:\secrets\smtp or \\host\share\smtp.
func absoluteReference(path string) bool {
	if strings.HasPrefix(path, "/") || strings.HasPrefix(path, `\\`) {
		return true
	}
	return len(path) >= 3 && ((path[0] >= 'A' && path[0] <= 'Z') || (path[0] >= 'a' && path[0] <= 'z')) &&
		path[1] == ':' && (path[2] == '\\' || path[2] == '/')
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
	return readRouteData(file, limit)
}

func readRouteData(file *os.File, limit int64) ([]byte, error) {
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
	transport := r.connections[claim.ConnectionKey].transport
	return deliverMail(ctx, store, claim, transport.send, transport)
}
