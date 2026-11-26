package storage

import (
	"context"
	"crypto/sha256"
	"errors"
	"net"
	"strconv"
	"strings"

	"github.com/go-sql-driver/mysql"
	"github.com/jackc/pgx/v5"
)

// ProvisionDestination identifies a logical database for provisioning retries.
// The primary stores only this checksum. Password and TLS changes can rotate
// independently of the endpoint, transport and database name.
func (s *Store) ProvisionDestination(ctx context.Context, dsn string) ([32]byte, error) {
	var network, address, database string
	var zero [32]byte
	switch s.engine {
	case PostgreSQL:
		cfg, err := pgx.ParseConfig(dsn)
		if err != nil {
			return zero, ErrInvalid
		}
		for _, fallback := range cfg.Fallbacks {
			if fallback.Host != cfg.Host || fallback.Port != cfg.Port {
				return zero, errors.New("network provisioning requires one logical PostgreSQL endpoint")
			}
		}
		// Modules and native recovery share the standard public schema. A
		// user-specific schema could resolve the same database to another site.
		var public bool
		if err := s.db.QueryRowContext(ctx, "SELECT current_database(), current_schema() IS NOT DISTINCT FROM 'public'").Scan(&database, &public); err != nil {
			return zero, err
		}
		if !public {
			return zero, errors.New("network provisioning requires the public PostgreSQL schema")
		}
		host := cfg.Host
		network = "tcp"
		if strings.HasPrefix(host, "/") {
			network = "unix"
		} else {
			host = strings.ToLower(host)
		}
		address = net.JoinHostPort(host, strconv.Itoa(int(cfg.Port)))
	case MySQL, MariaDB:
		cfg, err := mysql.ParseDSN(dsn)
		if err != nil {
			return zero, ErrInvalid
		}
		network, address = cfg.Net, cfg.Addr
		if strings.HasPrefix(network, "tcp") {
			address = strings.ToLower(address)
		}
		if err := s.db.QueryRowContext(ctx, "SELECT DATABASE()").Scan(&database); err != nil {
			return zero, err
		}
	default:
		return zero, ErrInvalid
	}
	if address == "" || database == "" {
		return zero, ErrInvalid
	}
	return sha256.Sum256([]byte(strings.Join([]string{string(s.engine), network, address, database}, "\x00"))), nil
}
