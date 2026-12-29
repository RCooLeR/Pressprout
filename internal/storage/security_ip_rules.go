package storage

import (
	"context"
	"database/sql"
	"errors"
	"net/netip"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
)

// IPRule is one entry of a site's own IP allow or block list. Pressprout
// enforces the lists itself, in every build, on the public origin and on the
// sign-in and account-recovery endpoints of the admin origin.
type IPRule struct {
	ID        uuid.UUID
	Network   netip.Prefix
	Action    string
	Note      string
	CreatedAt time.Time
	CreatedBy uuid.UUID
	// CreatorName is the creator's current username, empty after erasure.
	CreatorName string
	// ExpiresAt ends a temporary block; nil for a permanent entry.
	ExpiresAt *time.Time
}

// TemporaryBlockDurations are the lengths an operator can choose for a
// temporary block. Allow entries are always permanent.
var TemporaryBlockDurations = map[string]time.Duration{"1h": time.Hour, "24h": 24 * time.Hour, "7d": 7 * 24 * time.Hour}

// MaxIPRulesPerList bounds the work of matching one request against a list by default.
const (
	MaxIPRulesPerList = 256
	maxIPRulesCeiling = 2048
)

// ErrIPRuleLimit means the list already holds MaxIPRulesPerList entries.
var ErrIPRuleLimit = errors.New("the IP list is full")

// CanonicalIPNetwork parses an address or CIDR network into its masked form,
// with IPv4-mapped IPv6 written as IPv4. Zones are refused.
func CanonicalIPNetwork(raw string) (netip.Prefix, bool) {
	if len(raw) > 64 {
		return netip.Prefix{}, false
	}
	prefix, err := netip.ParsePrefix(raw)
	if err != nil {
		addr, err := netip.ParseAddr(raw)
		if err != nil || addr.Zone() != "" {
			return netip.Prefix{}, false
		}
		prefix = netip.PrefixFrom(addr, addr.BitLen())
	}
	if prefix.Addr().Zone() != "" {
		return netip.Prefix{}, false
	}
	if prefix.Addr().Is4In6() {
		if prefix.Bits() < 96 {
			return netip.Prefix{}, false
		}
		prefix = netip.PrefixFrom(prefix.Addr().Unmap(), prefix.Bits()-96)
	}
	return prefix.Masked(), prefix.IsValid()
}

func validIPRule(network netip.Prefix, action, note string) bool {
	if !network.IsValid() || network != network.Masked() || network.Addr().Is4In6() || network.Addr().Zone() != "" ||
		(action != "allow" && action != "block") || !utf8.ValidString(note) || utf8.RuneCountInString(note) > 200 {
		return false
	}
	for _, r := range note {
		if unicode.IsControl(r) {
			return false
		}
	}
	return true
}

// IPRules lists the site's rules, allow entries first, each list by network.
func (s *Store) IPRules(ctx context.Context, siteID uuid.UUID) ([]IPRule, error) {
	if siteID == uuid.Nil {
		return nil, ErrInvalid
	}
	// An expired temporary block no longer applies, even before the worker removes it.
	rows, err := s.db.QueryContext(ctx, s.bind(`SELECT r.rule_id,r.network,r.action,r.note,r.created_at,r.created_by,u.username,r.expires_at
		FROM security_ip_rules r LEFT JOIN site_users u ON u.site_id=r.site_id AND u.user_id=r.created_by AND u.erased_at IS NULL
		WHERE r.site_id=? AND (r.expires_at IS NULL OR r.expires_at>?) ORDER BY r.action,r.network LIMIT ?`),
		s.id(siteID), s.now().UTC(), 2*max(maxIPRulesCeiling, s.Limits().MaxIPRulesPerList)+2)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	rules := []IPRule{}
	for rows.Next() {
		var rule IPRule
		var network string
		var creator uuid.NullUUID
		var name sql.NullString
		var expires sql.NullTime
		if err := rows.Scan(&rule.ID, &network, &rule.Action, &rule.Note, &rule.CreatedAt, &creator, &name, &expires); err != nil {
			return nil, err
		}
		if expires.Valid {
			at := expires.Time.UTC()
			rule.ExpiresAt = &at
		}
		prefix, err := netip.ParsePrefix(network)
		if err != nil {
			return nil, err
		}
		rule.Network, rule.CreatedAt, rule.CreatedBy, rule.CreatorName = prefix, rule.CreatedAt.UTC(), creator.UUID, name.String
		rules = append(rules, rule)
	}
	return rules, rows.Err()
}

// AddIPRule adds a network to the allow or block list. A network can be in one
// list only; adding it again is a conflict, unless the entry already there is
// a temporary block that expired. A nonzero duration (one of
// TemporaryBlockDurations) makes a block temporary.
func (s *Store) AddIPRule(ctx context.Context, siteID, actorID uuid.UUID, network netip.Prefix, action, note string, duration time.Duration) (IPRule, error) {
	if siteID == uuid.Nil || actorID == uuid.Nil || !validIPRule(network, action, note) || duration < 0 || (duration > 0 && action != "block") {
		return IPRule{}, ErrInvalid
	}
	rule := IPRule{ID: uuid.New(), Network: network, Action: action, Note: note, CreatedAt: s.now().UTC().Truncate(time.Microsecond), CreatedBy: actorID}
	if duration > 0 {
		expires := rule.CreatedAt.Add(duration)
		rule.ExpiresAt = &expires
	}
	err := s.runWrite(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, s.bind(`DELETE FROM security_ip_rules WHERE site_id=? AND network=? AND expires_at<=?`),
			s.id(siteID), network.String(), rule.CreatedAt); err != nil {
			return err
		}
		var count int
		if err := tx.QueryRowContext(ctx, s.bind(`SELECT COUNT(*) FROM security_ip_rules WHERE site_id=? AND action=?`),
			s.id(siteID), action).Scan(&count); err != nil {
			return err
		}
		if count >= s.Limits().MaxIPRulesPerList {
			return ErrIPRuleLimit
		}
		var expires any
		if rule.ExpiresAt != nil {
			expires = *rule.ExpiresAt
		}
		_, err := tx.ExecContext(ctx, s.bind(`INSERT INTO security_ip_rules(site_id,rule_id,network,action,note,created_at,created_by,expires_at)
			VALUES (?,?,?,?,?,?,?,?)`), s.id(siteID), s.id(rule.ID), network.String(), action, note, rule.CreatedAt, s.id(actorID), expires)
		if uniqueViolation(err) {
			return ErrConflict
		}
		return err
	})
	if err != nil {
		return IPRule{}, err
	}
	return rule, nil
}

// DeleteIPRule removes one rule of the site.
func (s *Store) DeleteIPRule(ctx context.Context, siteID, ruleID uuid.UUID) error {
	if siteID == uuid.Nil || ruleID == uuid.Nil {
		return ErrInvalid
	}
	return s.runWrite(ctx, func(tx *sql.Tx) error {
		result, err := tx.ExecContext(ctx, s.bind(`DELETE FROM security_ip_rules WHERE site_id=? AND rule_id=?`), s.id(siteID), s.id(ruleID))
		if err != nil {
			return err
		}
		if affected, err := result.RowsAffected(); err != nil || affected == 0 {
			if err == nil {
				err = ErrNotFound
			}
			return err
		}
		return nil
	})
}
