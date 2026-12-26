package backup

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"os/exec"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/go-sql-driver/mysql"
	"github.com/jackc/pgx/v5"

	"github.com/RCooLeR/Pressprout/internal/storage"
)

// DumpDatabase streams a consistent native database backup.
func DumpDatabase(ctx context.Context, engine storage.Engine, dsn string, dst io.Writer) error {
	if dst == nil {
		return errors.New("database backup destination is required")
	}
	return runNativeDatabase(ctx, engine, dsn, false, nil, dst)
}

// RestoreDatabase loads a trusted native backup into a separately validated,
// empty database. MySQL-family DDL commits independently during restore.
func RestoreDatabase(ctx context.Context, engine storage.Engine, dsn string, src io.Reader) error {
	if src == nil {
		return errors.New("database restore source is required")
	}
	return runNativeDatabase(ctx, engine, dsn, true, src, nil)
}

// CheckNativeTools validates the DSN mapping and executable availability
// before the caller reserves a database or copies a large artifact set.
func CheckNativeTools(engine storage.Engine, dsn string, restore bool) error {
	name, _, _, err := nativeDatabaseCommand(engine, dsn, restore)
	if err != nil {
		return err
	}
	if _, err = exec.LookPath(name); err != nil {
		return fmt.Errorf("could not find %s on PATH", name)
	}
	if !restore && engine != storage.PostgreSQL {
		// The InnoDB and SQL event preflight needs the query client as well.
		return CheckNativeTools(engine, dsn, true)
	}
	return nil
}

func runNativeDatabase(ctx context.Context, engine storage.Engine, dsn string, restore bool, src io.Reader, dst io.Writer) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	name, args, connection, err := nativeDatabaseCommand(engine, dsn, restore)
	if err != nil {
		return err
	}
	if !restore && engine != storage.PostgreSQL {
		if err := checkMySQLDumpSource(ctx, engine, dsn); err != nil {
			return err
		}
	}
	return runNativeCommand(ctx, name, args, connection, src, dst)
}

type boundedStderr struct {
	buf bytes.Buffer
	max int
}

func (b *boundedStderr) Write(p []byte) (int, error) {
	if remaining := b.max - b.buf.Len(); remaining > 0 {
		if len(p) > remaining {
			b.buf.Write(p[:remaining])
		} else {
			b.buf.Write(p)
		}
	}
	return len(p), nil
}

var pgVersionDetailPattern = regexp.MustCompile(`server version:\s*([0-9]+(?:\.[0-9]+)?)\s*;\s*(pg_dump|pg_restore)\s+version:\s*([0-9]+(?:\.[0-9]+)?)`)

func formatNativeCommandError(name string, exitCode int, stderr string) error {
	lower := strings.ToLower(stderr)
	if (name == "pg_dump" || name == "pg_restore") &&
		(strings.Contains(lower, "server version mismatch") ||
			strings.Contains(lower, "unsupported version") ||
			strings.Contains(lower, "aborting because of server version mismatch")) {
		if m := pgVersionDetailPattern.FindStringSubmatch(lower); len(m) == 4 {
			return fmt.Errorf("%s failed with exit status %d: PostgreSQL client/server version mismatch (server %s, %s %s). Install PostgreSQL client tools matching the server major version and place that %s binary first on PATH", name, exitCode, m[1], m[2], m[3], name)
		}
		return fmt.Errorf("%s failed with exit status %d: PostgreSQL client/server version mismatch. Install PostgreSQL client tools matching the server major version and place that %s binary first on PATH", name, exitCode, name)
	}
	return fmt.Errorf("%s failed with exit status %d", name, exitCode)
}

func runNativeCommand(ctx context.Context, name string, args, connection []string, src io.Reader, dst io.Writer) error {
	command := exec.CommandContext(ctx, name, args...)
	command.Env = append(nativeClientEnvironment(os.Environ()), connection...)
	stderr := &boundedStderr{max: 4 << 10}
	command.Stdin, command.Stdout, command.Stderr = src, dst, stderr
	if err := command.Run(); err != nil {
		if err := ctx.Err(); err != nil {
			return err
		}
		var exited *exec.ExitError
		if errors.As(err, &exited) {
			return formatNativeCommandError(name, exited.ExitCode(), stderr.buf.String())
		}
		if command.Process != nil {
			return fmt.Errorf("could not stream data for %s", name)
		}
		return fmt.Errorf("could not run %s from PATH", name)
	}
	return nil
}

type outputPresence bool

func (p *outputPresence) Write(data []byte) (int, error) {
	if len(data) != 0 {
		*p = true
	}
	return len(data), nil
}

func checkMySQLDumpSource(ctx context.Context, engine storage.Engine, dsn string) error {
	name, args, connection, err := mysqlDatabaseCommand(engine, dsn, true)
	if err != nil {
		return err
	}
	// SHOW EVENTS requires EVENT on the database. A source with native jobs
	// cannot be restored safely while the target scheduler is active.
	args = append(args, "--skip-column-names", `--execute=SHOW EVENTS;
		SELECT 1 FROM information_schema.tables WHERE table_schema=DATABASE() AND table_type='BASE TABLE' AND engine<>'InnoDB' LIMIT 1`)
	var hasUnsupportedOutput outputPresence
	if err := runNativeCommand(ctx, name, args, connection, nil, &hasUnsupportedOutput); err != nil {
		return fmt.Errorf("inspect database tables and events (requires EVENT privilege): %w", err)
	}
	if hasUnsupportedOutput {
		return errors.New("native backups require an InnoDB-only database without scheduled SQL events")
	}
	return nil
}

func nativeClientEnvironment(parent []string) []string {
	env := make([]string, 0, len(parent))
	for _, entry := range parent {
		key, _, _ := strings.Cut(entry, "=")
		key = strings.ToUpper(key)
		if !strings.HasPrefix(key, "PG") && !strings.HasPrefix(key, "MYSQL") &&
			!strings.HasPrefix(key, "MARIADB") && !strings.HasPrefix(key, "LIBMYSQL") && !strings.HasPrefix(key, "LIBMARIADB") {
			env = append(env, entry)
		}
	}
	return env
}

func nativeDatabaseCommand(engine storage.Engine, dsn string, restore bool) (string, []string, []string, error) {
	switch engine {
	case storage.PostgreSQL:
		env, err := postgresEnvironment(dsn)
		if err != nil {
			return "", nil, nil, err
		}
		if restore {
			// The connection string selects direct restore mode. All target
			// details still come from the explicitly populated environment.
			return "pg_restore", []string{"--format=custom", "--no-password", "--dbname=application_name=pressprout-restore", "--single-transaction", "--exit-on-error", "--no-owner", "--no-acl", "--no-tablespaces"}, env, nil
		}
		return "pg_dump", []string{"--format=custom", "--no-password", "--no-owner", "--no-acl", "--no-tablespaces", "--exclude-table=public.pressprout_restore_state"}, env, nil
	case storage.MySQL, storage.MariaDB:
		return mysqlDatabaseCommand(engine, dsn, restore)
	default:
		return "", nil, nil, errors.New("unsupported native database engine")
	}
}

var postgresEnvironmentKeys = map[string]string{
	"host": "PGHOST", "port": "PGPORT", "user": "PGUSER", "dbname": "PGDATABASE", "password": "PGPASSWORD",
	"passfile": "PGPASSFILE", "connect_timeout": "PGCONNECT_TIMEOUT", "sslmode": "PGSSLMODE",
	"sslrootcert": "PGSSLROOTCERT", "sslcert": "PGSSLCERT", "sslkey": "PGSSLKEY",
	"sslsni": "PGSSLSNI", "target_session_attrs": "PGTARGETSESSIONATTRS",
}

func postgresEnvironment(dsn string) ([]string, error) {
	settings, err := postgresSettings(dsn)
	if err != nil {
		return nil, err
	}
	if settings["host"] == "" || settings["user"] == "" || settings["dbname"] == "" ||
		strings.ContainsAny(settings["host"], ",[]") || strings.HasPrefix(settings["host"], "@") || strings.Contains(settings["port"], ",") {
		return nil, errors.New("native PostgreSQL requires an explicit single host, user and database")
	}
	if os.Getenv("PGSERVICE") != "" || os.Getenv("PGHOSTADDR") != "" {
		return nil, errors.New("native PostgreSQL requires explicit connection settings without PGSERVICE or PGHOSTADDR")
	}
	for _, key := range []string{"port", "sslmode", "sslrootcert", "sslcert", "sslkey", "sslsni", "target_session_attrs", "connect_timeout", "passfile", "password"} {
		if settings[key] == "" && os.Getenv(postgresEnvironmentKeys[key]) != "" {
			return nil, errors.New("native PostgreSQL requires connection overrides in the DSN")
		}
	}
	for _, key := range []string{"PGOPTIONS", "PGSSLCERTMODE", "PGSSLPASSWORD", "PGSSLNEGOTIATION", "PGCHANNELBINDING", "PGREQUIREAUTH", "PGMINPROTOCOLVERSION", "PGMAXPROTOCOLVERSION"} {
		if os.Getenv(key) != "" {
			return nil, errors.New("unsupported ambient native PostgreSQL connection option")
		}
	}
	if settings["port"] == "" {
		settings["port"] = "5432"
	}
	if settings["sslmode"] == "" {
		settings["sslmode"] = "prefer"
	}
	if settings["sslrootcert"] == "system" {
		settings["sslmode"] = "verify-full"
	}
	switch settings["sslmode"] {
	case "disable", "allow", "prefer", "require", "verify-ca", "verify-full":
	default:
		return nil, errors.New("unsupported PostgreSQL TLS mode")
	}
	// The app uses pgx's effective connection settings. Verify our explicit
	// mapping resolves the same destination before handing anything to libpq.
	cfg, err := pgx.ParseConfig(dsn)
	if err != nil {
		return nil, errors.New("invalid PostgreSQL connection settings for native tools")
	}
	port, err := strconv.ParseUint(settings["port"], 10, 16)
	if err != nil || cfg.Host != settings["host"] || cfg.Port != uint16(port) ||
		cfg.User != settings["user"] || cfg.Database != settings["dbname"] {
		return nil, errors.New("native PostgreSQL connection differs from the application target")
	}
	for _, fallback := range cfg.Fallbacks {
		if fallback.Host != cfg.Host || fallback.Port != cfg.Port {
			return nil, errors.New("native PostgreSQL connection has an ambiguous fallback target")
		}
	}
	settings["port"] = strconv.FormatUint(port, 10)
	// Use pgx's selection for an explicit passfile, never libpq's potentially
	// different implicit authorizations, matching rules, or file permissions.
	switch {
	case settings["password"] != "":
		if cfg.Password != settings["password"] {
			return nil, errors.New("native PostgreSQL password differs from the application connection")
		}
	case settings["passfile"] != "":
		if cfg.Password == "" && settings["passfile"] != os.DevNull {
			return nil, errors.New("native PostgreSQL passfile did not supply a password for the application target")
		}
	case cfg.Password != "":
		return nil, errors.New("native PostgreSQL requires an explicit password or passfile in the DSN")
	}
	settings["password"] = cfg.Password
	settings["passfile"] = os.DevNull
	env := []string{"PGCLIENTENCODING=UTF8", "PGGSSENCMODE=disable", "PGOPTIONS=-c timezone=UTC"}
	for key, value := range settings {
		if strings.IndexByte(value, 0) >= 0 {
			return nil, errors.New("invalid native PostgreSQL connection setting")
		}
		env = append(env, postgresEnvironmentKeys[key]+"="+value)
	}
	return env, nil
}

func postgresSettings(dsn string) (map[string]string, error) {
	settings := make(map[string]string)
	put := func(key, value string) error {
		if key == "database" {
			key = "dbname"
		}
		if _, ok := postgresEnvironmentKeys[key]; !ok {
			return errors.New("unsupported native PostgreSQL connection parameter")
		}
		if _, duplicate := settings[key]; duplicate {
			return errors.New("duplicate native PostgreSQL connection parameter")
		}
		settings[key] = value
		return nil
	}
	if strings.HasPrefix(dsn, "postgres://") || strings.HasPrefix(dsn, "postgresql://") {
		uri, err := url.Parse(dsn)
		if err != nil || uri.Fragment != "" {
			return nil, errors.New("invalid native PostgreSQL connection URI")
		}
		if uri.User != nil {
			settings["user"] = uri.User.Username()
			if password, ok := uri.User.Password(); ok {
				settings["password"] = password
			}
		}
		if host := uri.Hostname(); host != "" {
			settings["host"] = host
		}
		if port := uri.Port(); port != "" {
			settings["port"] = port
		}
		if database := strings.TrimPrefix(uri.Path, "/"); database != "" {
			settings["dbname"] = database
		}
		// libpq and pgx treat '+' literally in connection URIs.
		query, err := url.ParseQuery(strings.ReplaceAll(uri.RawQuery, "+", "%2B"))
		if err != nil {
			return nil, errors.New("invalid native PostgreSQL connection URI parameters")
		}
		for key, values := range query {
			if len(values) != 1 {
				return nil, errors.New("duplicate native PostgreSQL connection parameter")
			}
			value := values[0]
			if key == "ssl" && value == "true" {
				key, value = "sslmode", "require"
			}
			if err := put(key, value); err != nil {
				return nil, err
			}
		}
		return settings, nil
	}
	const space = " \n\r\t\v\f"
	for dsn = strings.TrimLeft(dsn, space); dsn != ""; dsn = strings.TrimLeft(dsn, space) {
		key, remainder, ok := strings.Cut(dsn, "=")
		if !ok {
			return nil, errors.New("invalid native PostgreSQL keyword connection string")
		}
		key = strings.TrimRight(key, space)
		dsn = strings.TrimLeft(remainder, space)
		quoted := strings.HasPrefix(dsn, "'")
		if quoted {
			dsn = dsn[1:]
		}
		var value strings.Builder
		closed := !quoted
		for dsn != "" {
			c := dsn[0]
			if !quoted && strings.IndexByte(space, c) >= 0 {
				break
			}
			dsn = dsn[1:]
			if quoted && c == '\'' {
				closed = true
				break
			}
			if c == '\\' {
				if dsn == "" {
					return nil, errors.New("invalid native PostgreSQL escape")
				}
				c, dsn = dsn[0], dsn[1:]
			}
			value.WriteByte(c)
		}
		if !closed || (dsn != "" && strings.IndexByte(space, dsn[0]) < 0) {
			return nil, errors.New("invalid native PostgreSQL keyword value")
		}
		if err := put(key, value.String()); err != nil {
			return nil, err
		}
	}
	return settings, nil
}

func mysqlDatabaseCommand(engine storage.Engine, dsn string, restore bool) (string, []string, []string, error) {
	cfg, err := mysql.ParseDSN(dsn)
	if err != nil || cfg.DBName == "" || cfg.User == "" || strings.ContainsAny(cfg.Passwd, "\x00") {
		return "", nil, nil, errors.New("invalid native MySQL-family connection string")
	}
	if cfg.ServerPubKey != "" || cfg.RejectReadOnly || cfg.AllowCleartextPasswords || cfg.AllowOldPasswords ||
		!cfg.AllowNativePasswords || cfg.ReadTimeout != 0 || cfg.WriteTimeout != 0 {
		return "", nil, nil, errors.New("unsupported native MySQL-family connection option")
	}
	for key := range cfg.Params {
		if key != "time_zone" {
			return "", nil, nil, errors.New("unsupported native MySQL-family session parameter")
		}
	}
	name := "mysqldump"
	args := []string{"--no-defaults"}
	if engine == storage.MySQL {
		args = append(args, "--no-login-paths")
	}
	args = append(args, "--user="+cfg.User, "--default-character-set=utf8mb4", "--max-allowed-packet=1G")
	switch cfg.Net {
	case "tcp":
		host, port, err := net.SplitHostPort(cfg.Addr)
		if err != nil || host == "" || port == "" {
			return "", nil, nil, errors.New("invalid native MySQL-family TCP address")
		}
		args = append(args, "--protocol=TCP", "--host="+host, "--port="+port)
	case "unix":
		if runtime.GOOS == "windows" {
			return "", nil, nil, errors.New("native MySQL-family Unix sockets require a Unix client")
		}
		args = append(args, "--protocol=SOCKET", "--socket="+cfg.Addr)
	default:
		return "", nil, nil, errors.New("unsupported native MySQL-family transport")
	}
	if cfg.Timeout > 0 {
		seconds := (cfg.Timeout-1)/time.Second + 1
		args = append(args, "--connect-timeout="+strconv.FormatInt(int64(seconds), 10))
	}
	tlsArgs, err := mysqlTLSArgs(engine, cfg)
	if err != nil {
		return "", nil, nil, err
	}
	args = append(args, tlsArgs...)
	if engine == storage.MariaDB {
		name = "mariadb-dump"
	}
	if restore {
		name = "mysql"
		if engine == storage.MariaDB {
			name = "mariadb"
		}
		args = append(args, "--batch", "--binary-mode", "--local-infile=0", "--skip-reconnect", "--database="+cfg.DBName)
	} else {
		args = append(args, "--single-transaction", "--quick", "--hex-blob", "--skip-add-drop-table", "--skip-add-locks", "--skip-disable-keys", "--tz-utc",
			"--no-tablespaces", "--routines", "--ignore-table="+cfg.DBName+".pressprout_restore_state")
		if engine == storage.MySQL {
			args = append(args, "--set-gtid-purged=OFF")
		}
		args = append(args, "--", cfg.DBName)
	}
	return name, args, []string{"MYSQL_PWD=" + cfg.Passwd}, nil
}

func mysqlTLSArgs(engine storage.Engine, cfg *mysql.Config) ([]string, error) {
	mode := cfg.TLSConfig
	fallback := cfg.AllowFallbackToPlaintext || mode == "preferred"
	if (mode == "" || mode == "false") && cfg.TLS == nil {
		if engine == storage.MariaDB {
			return []string{"--disable-ssl"}, nil
		}
		return []string{"--ssl-mode=DISABLED", "--get-server-public-key"}, nil
	}
	if cfg.Net != "tcp" || (mode != "true" && mode != "skip-verify" && mode != "preferred") {
		return nil, errors.New("unsupported native MySQL-family TLS configuration")
	}
	if fallback {
		if engine == storage.MariaDB || mode == "true" {
			return nil, errors.New("unsupported native MySQL-family TLS fallback policy")
		}
		return []string{"--ssl-mode=PREFERRED", "--get-server-public-key"}, nil
	}
	if mode == "skip-verify" {
		if engine == storage.MariaDB {
			return []string{"--ssl", "--disable-ssl-verify-server-cert"}, nil
		}
		return []string{"--ssl-mode=REQUIRED"}, nil
	}
	ca, err := nativeCABundle()
	if err != nil {
		return nil, err
	}
	if engine == storage.MariaDB {
		return []string{"--ssl", "--ssl-verify-server-cert", "--ssl-ca=" + ca}, nil
	}
	return []string{"--ssl-mode=VERIFY_IDENTITY", "--ssl-ca=" + ca}, nil
}

func nativeCABundle() (string, error) {
	files := []string{"/etc/ssl/certs/ca-certificates.crt", "/etc/pki/tls/certs/ca-bundle.crt", "/etc/ssl/cert.pem"}
	if configured := os.Getenv("SSL_CERT_FILE"); configured != "" {
		files = []string{configured}
	}
	for _, path := range files {
		if info, err := os.Stat(path); err == nil && info.Mode().IsRegular() {
			return path, nil
		}
	}
	return "", errors.New("native TLS verification requires a PEM trust bundle via SSL_CERT_FILE")
}
