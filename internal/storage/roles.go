package storage

import (
	"context"
	"database/sql"
	"errors"
	"math"
	"regexp"
	"strings"

	"github.com/google/uuid"
)

// RoleCapabilities is a set of area capabilities. Each capability holds its
// whole area: nothing inside an area is finer.
type RoleCapabilities int64

// These bits are part of the stored role format.
const (
	capContent RoleCapabilities = 1 << iota
	capSEO
	capPublish
	capMedia
	capMenus
	capTaxonomy
	capDiscussion
	capForms
	capThemes
	capAnalytics
	capDownloads
	capUsers
	capSettings
	// capAgents lets a user connect an AI agent over remote MCP (schema 321).
	// It is not an area: no OAuth scope or personal key carries it.
	capAgents
	// capAdminBar lets a signed-in user see the public frontend admin bar (schema 344).
	capAdminBar
	// capDebugBar lets a signed-in user enable the in-page debug bar and inspect
	// request traces and warning/error logs (schema 344).
	capDebugBar
	// capView lets a user read and preview drafts without editing (schema 468).
	capView
	// capOwnContent lets a user create and edit their own drafts (schema 468).
	capOwnContent
	// capReview lets a user approve or request changes on editorial reviews
	// without holding publish rights (schema 468).
	capReview
	// capTrash lets a user move unpublished drafts to Trash and restore from
	// Trash. Trashing a published article still requires capPublish (schema 468).
	capTrash

	// areaCapabilities are the thirteen areas, which are also the OAuth
	// scopes an agent connection can be granted.
	areaCapabilities = capSettings<<1 - 1
	allCapabilities  = capTrash<<1 - 1
	// Reading and previewing any draft in scope come with content, SEO,
	// publishing, view, review or trash. capOwnContent covers own drafts only.
	draftReaders = capContent | capSEO | capPublish | capView | capReview | capTrash
)

var roleCapabilities = []struct {
	name string
	bit  RoleCapabilities
}{
	{"content", capContent}, {"seo", capSEO}, {"publish", capPublish}, {"media", capMedia}, {"menus", capMenus},
	{"taxonomy", capTaxonomy}, {"discussion", capDiscussion}, {"forms", capForms}, {"themes", capThemes},
	{"analytics", capAnalytics}, {"downloads", capDownloads}, {"users", capUsers}, {"settings", capSettings},
	{"agents", capAgents}, {"admin_bar", capAdminBar}, {"debug_bar", capDebugBar},
	{"view", capView}, {"own_content", capOwnContent}, {"review", capReview}, {"trash", capTrash},
}

// builtInRoles are the fixed capability sets of the built-in roles.
var builtInRoles = map[string]RoleCapabilities{
	"admin":        allCapabilities,
	"editor":       capContent | capSEO | capMedia | capTaxonomy | capDiscussion | capForms | capAdminBar,
	"publisher":    capPublish | capAdminBar,
	"translator":   capContent | capSEO | capAdminBar,
	"viewer":       capView | capAdminBar,
	"author":       capOwnContent | capMedia | capAdminBar,
	"reviewer":     capView | capReview | capAdminBar,
	"garden_admin": areaCapabilities | capAdminBar | capView | capOwnContent | capReview | capTrash,
}

// builtInRoleOrder lists every built-in role in a stable deterministic order.
var builtInRoleOrder = []string{
	"admin", "editor", "publisher", "translator", "viewer", "author", "reviewer", "garden_admin",
}

// effectiveCapabilities expands implied capabilities so existing roles and
// 13-area scopes keep working cleanly: content implies own_content and view;
// publish implies review, trash and view; SEO, review and trash imply view.
func effectiveCapabilities(bits RoleCapabilities) RoleCapabilities {
	eff := bits
	if eff&capContent != 0 {
		eff |= capOwnContent | capView
	}
	if eff&capPublish != 0 {
		eff |= capReview | capTrash | capView
	}
	if eff&(capSEO|capReview|capTrash) != 0 {
		eff |= capView
	}
	return eff
}

// CapabilityNames lists every capability in a stable order.
func CapabilityNames() []string { return capabilityNames(allCapabilities) }

// AgentScopeNames lists the OAuth scopes of an agent connection: the thirteen
// area capabilities, without agents.
func AgentScopeNames() []string { return capabilityNames(areaCapabilities) }

// BuiltInRoleCapabilities names the capabilities of a built-in role.
func BuiltInRoleCapabilities(role string) []string { return capabilityNames(builtInRoles[role]) }

// agentReadsDraftsSQL is a predicate over agent_connections c that is true
// when the connection holds a scope that reads drafts (draftReaders).
const agentReadsDraftsSQL = "(c.capabilities & 7)<>0"

var customRoleID = regexp.MustCompile(`^custom:[a-z][a-z0-9-]{0,39}$`)

func IsCustomRole(role string) bool { return customRoleID.MatchString(role) }

type RoleDefinition struct {
	ID           string   `json:"id"`
	Label        string   `json:"label"`
	Capabilities []string `json:"capabilities"`
	Version      int64    `json:"version"`
}

func parseRoleCapabilities(names []string) (RoleCapabilities, error) {
	var bits RoleCapabilities
	for _, name := range names {
		var selected RoleCapabilities
		for _, c := range roleCapabilities {
			if c.name == name {
				selected = c.bit
				break
			}
		}
		if selected == 0 || bits&selected != 0 {
			return 0, ErrInvalid
		}
		bits |= selected
	}
	return bits, nil
}

// holds reports whether bits hold a named capability (after expanding implied
// capabilities). "content.read_draft" and "content.preview" come with any
// draft-reading capability (content, SEO, publish, view, review or trash).
func (bits RoleCapabilities) holds(capability string) bool {
	eff := effectiveCapabilities(bits)
	if capability == "content.read_draft" || capability == "content.preview" {
		return eff&capView != 0
	}
	for _, c := range roleCapabilities {
		if c.name == capability {
			return eff&c.bit != 0
		}
	}
	return false
}

// languageCapabilities work inside a grant's or key's language; the others
// cover the whole site and need no language.
const languageCapabilities = capContent | capSEO | capPublish | capDiscussion | capForms | capView | capOwnContent | capReview | capTrash

func capabilityNames(bits RoleCapabilities) []string {
	names := make([]string, 0, len(roleCapabilities))
	for _, c := range roleCapabilities {
		if bits&c.bit != 0 {
			names = append(names, c.name)
		}
	}
	return names
}

func persistedRole(role string) (builtIn, custom any, err error) {
	switch role {
	case "admin", "editor", "publisher", "translator", "viewer", "author", "reviewer", "garden_admin":
		return role, nil, nil
	default:
		if IsCustomRole(role) {
			return nil, role, nil
		}
		return nil, nil, ErrInvalid
	}
}

func (s *Store) requireSiteRole(ctx context.Context, tx *sql.Tx, siteID uuid.UUID, custom any) error {
	if custom == nil {
		return nil
	}
	var version int64
	err := tx.QueryRowContext(ctx, s.bind(`SELECT version FROM site_roles WHERE site_id=? AND role_id=?`), s.id(siteID), custom).Scan(&version)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	return err
}

func (s *Store) SiteRole(ctx context.Context, siteID uuid.UUID, id string) (RoleDefinition, error) {
	if siteID == uuid.Nil || !IsCustomRole(id) {
		return RoleDefinition{}, ErrInvalid
	}
	var result RoleDefinition
	var bits RoleCapabilities
	err := s.db.QueryRowContext(ctx, s.bind(`SELECT role_id,label,capabilities,version FROM site_roles WHERE site_id=? AND role_id=?`),
		s.id(siteID), id).Scan(&result.ID, &result.Label, &bits, &result.Version)
	if errors.Is(err, sql.ErrNoRows) {
		return RoleDefinition{}, ErrNotFound
	}
	result.Capabilities = capabilityNames(bits)
	return result, err
}

func (s *Store) SiteRoles(ctx context.Context, siteID uuid.UUID, after string, limit int) ([]RoleDefinition, error) {
	if siteID == uuid.Nil || (after != "" && !IsCustomRole(after)) || limit < 1 || limit > 101 {
		return nil, ErrInvalid
	}
	rows, err := s.db.QueryContext(ctx, s.bind(`SELECT role_id,label,capabilities,version FROM site_roles
		WHERE site_id=? AND role_id>? ORDER BY role_id LIMIT ?`), s.id(siteID), after, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := make([]RoleDefinition, 0, limit)
	for rows.Next() {
		var def RoleDefinition
		var bits RoleCapabilities
		if err := rows.Scan(&def.ID, &def.Label, &bits, &def.Version); err != nil {
			return nil, err
		}
		def.Capabilities = capabilityNames(bits)
		result = append(result, def)
	}
	return result, rows.Err()
}

// SetSiteRole installs or revises a custom role. Capability changes invalidate
// every assigned credential and its dependent preview grants in the same write.
func (s *Store) SetSiteRole(ctx context.Context, siteID uuid.UUID, id, label string, capabilities []string, expected int64) (RoleDefinition, error) {
	if siteID == uuid.Nil || !IsCustomRole(id) || label == "" || strings.TrimSpace(label) != label ||
		len(label) > 128 || !portableText(label) || expected < 0 || expected == math.MaxInt64 {
		return RoleDefinition{}, ErrInvalid
	}
	bits, err := parseRoleCapabilities(capabilities)
	if err != nil {
		return RoleDefinition{}, err
	}
	result := RoleDefinition{ID: id, Label: label, Capabilities: capabilityNames(bits), Version: expected + 1}
	// This is the trusted local operator command (pressprout role set): its
	// changes are audited with a nil actor in the same transaction.
	if expected == 0 {
		// A new definition has no grantees and can be prepared before bootstrap.
		err = s.runWrite(ctx, func(tx *sql.Tx) error {
			_, err := tx.ExecContext(ctx, s.bind(`INSERT INTO site_roles(site_id,role_id,label,capabilities,version) VALUES (?,?,?,?,1)`),
				s.id(siteID), id, label, bits)
			if uniqueViolation(err) {
				return ErrConflict
			}
			if err != nil {
				return err
			}
			return s.writeAccountAudit(ctx, tx, siteID, uuid.Nil, AuditRoleCreated, uuid.Nil, id,
				RoleAuditDetails{Label: label, Capabilities: result.Capabilities})
		})
		if err != nil {
			return RoleDefinition{}, err
		}
		return result, nil
	}
	err = s.runWrite(ctx, func(tx *sql.Tx) error {
		// Use the same access-row → users order as grants. An existing user
		// row guarantees an access row; never reserve one before bootstrap.
		if _, err := tx.ExecContext(ctx, s.bind(`UPDATE dependency_generations SET generation=generation+1
			WHERE site_id=? AND scope='access' AND scope_key=''`), s.id(siteID)); err != nil {
			return err
		}
		var current int64
		var oldBits RoleCapabilities
		var oldLabel string
		err := tx.QueryRowContext(ctx, s.bind(`SELECT version,capabilities,label FROM site_roles
			WHERE site_id=? AND role_id=? FOR UPDATE`), s.id(siteID), id).Scan(&current, &oldBits, &oldLabel)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if current != expected {
			return ErrConflict
		}
		if _, err = tx.ExecContext(ctx, s.bind(`UPDATE site_roles SET label=?,capabilities=?,version=?
			WHERE site_id=? AND role_id=?`), label, bits, result.Version, s.id(siteID), id); err != nil {
			return err
		}
		details := RoleAuditDetails{Label: label, Capabilities: result.Capabilities, PreviousLabel: oldLabel,
			PreviousCapabilities: capabilityNames(oldBits)}
		if bits == oldBits {
			return s.writeAccountAudit(ctx, tx, siteID, uuid.Nil, AuditRoleUpdated, uuid.Nil, id, details)
		}
		signedOut, err := tx.ExecContext(ctx, s.bind(`UPDATE site_users SET credential_version=credential_version+1
			WHERE site_id=? AND user_id IN (SELECT user_id FROM site_user_grants WHERE site_id=? AND custom_role=?)`), s.id(siteID), s.id(siteID), id)
		if err != nil {
			return err
		}
		if details.SignedOut, err = signedOut.RowsAffected(); err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, s.bind(`UPDATE site_user_recovery SET `+clearPasswordReset+
			` WHERE site_id=? AND token_digest IS NOT NULL AND user_id IN
			(SELECT user_id FROM site_user_grants WHERE site_id=? AND custom_role=?)`), s.id(siteID), s.id(siteID), id); err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, s.bind(`DELETE FROM user_sessions WHERE site_id=? AND user_id IN
			(SELECT user_id FROM site_user_grants WHERE site_id=? AND custom_role=?)`), s.id(siteID), s.id(siteID), id); err != nil {
			return err
		}
		return s.writeAccountAudit(ctx, tx, siteID, uuid.Nil, AuditRoleUpdated, uuid.Nil, id, details)
	})
	if err != nil {
		return RoleDefinition{}, err
	}
	return result, nil
}
