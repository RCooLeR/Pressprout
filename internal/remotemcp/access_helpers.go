package remotemcp

import (
	"context"
	"encoding/base64"
	"encoding/binary"
	"strconv"
	"strings"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/storage"
)

// callerGrant summarizes the live effective permissions of an MCP caller
// (OAuth agent connection or personal key) so bespoke domain tools enforce
// exact live capabilities, locale limits, and personal-key public-write bans.
type callerGrant struct {
	ActorID     uuid.UUID
	Account     string
	ClientName  string
	Locale      string
	Scopes      []string
	Access      storage.Access
	Direct      bool
	PersonalKey bool
}

func callerGrantFromSession(c caller, agent *storage.AgentSession, key *storage.PersonalKeyMCPSession) callerGrant {
	if agent != nil {
		return callerGrant{
			ActorID:    agent.ActorID,
			Account:    agent.Account,
			ClientName: agent.ClientName,
			Locale:     agent.Locale,
			Scopes:     agent.Scopes,
			Access:     storage.AccessFromCapabilities(agent.Locale, agent.Scopes),
			Direct:     agent.DirectPublication,
		}
	}
	if key != nil {
		return callerGrant{
			ActorID:     c.Key.ActorID,
			Account:     key.Account,
			Locale:      key.Locale,
			Scopes:      key.Capabilities,
			Access:      storage.AccessFromCapabilities(key.Locale, key.Capabilities),
			PersonalKey: true,
		}
	}
	return callerGrant{PersonalKey: c.personalKey()}
}

func (s *Server) readCallerGrant(ctx context.Context, c caller) (callerGrant, error) {
	if c.personalKey() {
		session, err := s.readKeySession(ctx, c)
		if err != nil {
			return callerGrant{}, err
		}
		return callerGrantFromSession(c, nil, &session), nil
	}
	session, err := s.Store.ReadAgentSession(ctx, c.OAuth)
	if err != nil {
		return callerGrant{}, err
	}
	return callerGrantFromSession(c, &session, nil), nil
}

func (g callerGrant) Has(capability string) bool {
	return hasName(g.Scopes, capability)
}

func (g callerGrant) SiteWide(capability string) bool {
	return g.Locale == "" && g.Has(capability)
}

func (g callerGrant) CanReadDraft() bool {
	return g.Has("content") || g.Has("seo") || g.Has("publish")
}

func (g callerGrant) AllowsLocale(capability, locale string) bool {
	if !g.Has(capability) {
		return false
	}
	return g.Locale == "" || g.Locale == locale
}

// CanMutatePublic enforces rule D5: personal keys may read and make private
// draft changes, never mutate public-facing site configuration or assets.
func (g callerGrant) CanMutatePublic() bool {
	return !g.PersonalKey
}

func (g callerGrant) EditorialScope(siteID uuid.UUID, needs ...storage.Capability) storage.EditorialScope {
	var reach storage.Reach
	for _, need := range needs {
		reach = reach.Union(g.Access.Reach(need))
	}
	return storage.EditorialScope{SiteID: siteID, Reach: reach}
}

// objectSchema builds an Anthropic-strict JSON Schema object definition
// (properties is always a map, required is omitted when empty).
func objectSchema(properties map[string]any, required ...string) map[string]any {
	if properties == nil {
		properties = map[string]any{}
	}
	schema := map[string]any{
		"type":                 "object",
		"additionalProperties": false,
		"properties":           properties,
	}
	if len(required) > 0 {
		schema["required"] = required
	}
	return schema
}

// parseVersionTag parses a strong ETag ("42") or decimal version string ("42")
// into a nonnegative version number.
func parseVersionTag(raw string, minVal int64) (int64, bool) {
	s := strings.TrimSpace(raw)
	if len(s) >= 2 && s[0] == '"' && s[len(s)-1] == '"' {
		s = s[1 : len(s)-1]
	}
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil || n < minVal || strconv.FormatInt(n, 10) != s {
		return 0, false
	}
	return n, true
}

func decodeUsageCursor(value string) (*storage.ReferenceUsageCursor, bool) {
	if value == "" {
		return nil, true
	}
	if len(value) != base64.RawURLEncoding.EncodedLen(28) {
		return nil, false
	}
	raw, err := base64.RawURLEncoding.Strict().DecodeString(value)
	if err != nil || len(raw) != 28 {
		return nil, false
	}
	return &storage.ReferenceUsageCursor{
		ContentID: uuid.UUID(raw[:16]),
		Revision:  int64(binary.BigEndian.Uint64(raw[16:24])),
		Ordinal:   int(binary.BigEndian.Uint32(raw[24:])),
	}, true
}

func encodeUsageCursor(entry storage.ReferenceUse) string {
	var raw [28]byte
	copy(raw[:16], entry.ContentID[:])
	binary.BigEndian.PutUint64(raw[16:24], uint64(entry.Revision))
	binary.BigEndian.PutUint32(raw[24:], uint32(entry.Ordinal))
	return base64.RawURLEncoding.EncodeToString(raw[:])
}
