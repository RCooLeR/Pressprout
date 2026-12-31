package roleservice

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"strconv"
	"time"

	"github.com/RCooLeR/Pressprout/internal/storage"
	"github.com/google/uuid"
)

// At most 100 audit details of 4 KiB each can expand sixfold under JSON
// escaping. Four MiB also leaves room for bounded IDs, usernames and metadata.
const AuditResponseLimit = 4 << 20

var ErrAuditResponseTooLarge = errors.New("account audit response exceeds bound")

type AuditQuery struct {
	Filter        storage.AccountAuditQuery
	BeforeVersion int64
	Limit         int
}
type AuditEntry struct {
	ID            uuid.UUID       `json:"id"`
	Action        string          `json:"action"`
	ActorID       *uuid.UUID      `json:"actor_id,omitempty"`
	ActorUsername string          `json:"actor_username,omitempty"`
	UserID        *uuid.UUID      `json:"user_id,omitempty"`
	Username      string          `json:"username,omitempty"`
	RoleID        string          `json:"role_id,omitempty"`
	Details       json.RawMessage `json:"details"`
	CreatedAt     time.Time       `json:"created_at"`
}
type AuditPage struct {
	Items []AuditEntry `json:"items"`
	Next  string       `json:"next,omitempty"`
}
type HistoryGrant struct {
	Role   string          `json:"role"`
	Locale string          `json:"locale,omitempty"`
	Grants []storage.Grant `json:"grants,omitempty"`
}
type HistoryEntry struct {
	Version     int64        `json:"version"`
	ActorID     *uuid.UUID   `json:"actor_id"`
	ActorSource string       `json:"actor_source"`
	ChangedAt   time.Time    `json:"changed_at"`
	Before      HistoryGrant `json:"before"`
	After       HistoryGrant `json:"after"`
}
type HistoryPage struct {
	Items []HistoryEntry `json:"items"`
	Next  string         `json:"next,omitempty"`
}
type AuditResult struct {
	Data    any
	targets []uuid.UUID
	Release storage.OperationRelease
}

func historyGrant(g storage.UserGrant) HistoryGrant {
	return HistoryGrant{Role: g.Role, Locale: g.Locale, Grants: g.Grants}
}
func ParseAuditQuery(op, raw string) (AuditQuery, error) {
	invalid := func(category, detail string) (AuditQuery, error) { return AuditQuery{}, &QueryError{category, detail} }
	out := AuditQuery{Limit: 50}
	if op != "listAccountActivity" && op != "listManagedUserGrantHistory" {
		return out, storage.ErrInvalid
	}
	values, err := url.ParseQuery(raw)
	if len(raw) > 8192 || err != nil {
		return invalid("query", "Invalid user management query parameters.")
	}
	for k, v := range values {
		allowed := k == "limit" || k == "before" || op == "listAccountActivity" && (k == "user" || k == "role" || k == "kind")
		if !allowed || len(v) != 1 || v[0] == "" {
			return invalid("query", "Invalid user management query parameters.")
		}
	}
	if values.Has("limit") {
		n, e := strconv.Atoi(values.Get("limit"))
		if e != nil || n < 1 || n > 100 || strconv.Itoa(n) != values.Get("limit") {
			return invalid("limit", "Invalid user management page size.")
		}
		out.Limit = n
	}
	if op == "listManagedUserGrantHistory" {
		if values.Has("before") {
			n, e := strconv.ParseInt(values.Get("before"), 10, 64)
			if e != nil || n < 1 || strconv.FormatInt(n, 10) != values.Get("before") {
				return invalid("cursor", "Invalid grant version cursor.")
			}
			out.BeforeVersion = n
		}
		return out, nil
	}
	for _, entry := range []struct {
		name   string
		target *uuid.UUID
	}{{"user", &out.Filter.UserID}, {"before", &out.Filter.Before}} {
		if values.Has(entry.name) {
			id, e := uuid.Parse(values.Get(entry.name))
			if e != nil || id == uuid.Nil {
				return invalid("query", "Invalid account activity query parameters.")
			}
			*entry.target = id
		}
	}
	if values.Has("role") {
		out.Filter.RoleID = values.Get("role")
		if !storage.IsCustomRole(out.Filter.RoleID) || values.Has("user") {
			return invalid("query", "Invalid account activity query parameters.")
		}
	}
	if values.Has("kind") {
		out.Filter.Kind = values.Get("kind")
		if out.Filter.Kind != "role" && out.Filter.Kind != "account" {
			return invalid("query", "Invalid account activity query parameters.")
		}
	}
	return out, nil
}
func ReadAudit(ctx context.Context, store *storage.Store, a storage.OperationAuthority, op, raw string, userID uuid.UUID) (AuditResult, error) {
	proof, err := store.PrepareSiteOperation(ctx, a, op)
	if err != nil {
		return AuditResult{}, err
	}
	fail := func(err error) (AuditResult, error) {
		if fence := store.FenceOperationRelease(ctx, proof); fence != nil {
			return AuditResult{}, fence
		}
		return AuditResult{}, err
	}
	q, err := ParseAuditQuery(op, raw)
	if err != nil {
		return fail(err)
	}
	actor := proof.ActorID()
	if actor == uuid.Nil {
		return fail(storage.ErrEditorialCredentials)
	}
	result := AuditResult{Release: proof, targets: []uuid.UUID{}}
	if op == "listManagedUserGrantHistory" {
		if userID == uuid.Nil {
			return fail(storage.ErrInvalid)
		}
		changes, e := store.ManagedUserGrantHistory(ctx, a.SiteID, actor, userID, q.BeforeVersion, q.Limit+1)
		if e != nil {
			return fail(e)
		}
		page := HistoryPage{Items: make([]HistoryEntry, 0, min(q.Limit, len(changes)))}
		if len(changes) > q.Limit {
			page.Next = strconv.FormatInt(changes[q.Limit-1].Version, 10)
			changes = changes[:q.Limit]
		}
		for _, c := range changes {
			var actor *uuid.UUID
			if c.ActorID != uuid.Nil {
				actor = new(c.ActorID)
			}
			page.Items = append(page.Items, HistoryEntry{Version: c.Version, ActorID: actor, ActorSource: c.ActorSource, ChangedAt: c.ChangedAt, Before: historyGrant(c.Before), After: historyGrant(c.After)})
		}
		result.Data = page
		result.targets = []uuid.UUID{userID}
		return result, nil
	}
	entries, e := store.AccountAudit(ctx, a.SiteID, actor, q.Filter, q.Limit+1)
	if e != nil {
		return fail(e)
	}
	page := AuditPage{Items: make([]AuditEntry, 0, min(q.Limit, len(entries)))}
	if len(entries) > q.Limit {
		page.Next = entries[q.Limit-1].ID.String()
		entries = entries[:q.Limit]
	}
	seen := map[uuid.UUID]bool{}
	for _, entry := range entries {
		if len(entry.Details) > 4096 {
			return fail(storage.ErrInvalid)
		}
		item := AuditEntry{ID: entry.ID, Action: entry.Action, ActorUsername: entry.ActorUsername, Username: entry.Username, RoleID: entry.RoleID, Details: entry.Details, CreatedAt: entry.CreatedAt}
		if entry.ActorID != uuid.Nil {
			id := entry.ActorID
			item.ActorID = &id
			if entry.ActorUsername != "" && !seen[id] {
				result.targets = append(result.targets, id)
				seen[id] = true
			}
		}
		if entry.UserID != uuid.Nil {
			id := entry.UserID
			item.UserID = &id
			if entry.Username != "" && !seen[id] {
				result.targets = append(result.targets, id)
				seen[id] = true
			}
		}
		page.Items = append(page.Items, item)
	}
	result.Data = page
	return result, nil
}
func EncodeAuditAndFence(ctx context.Context, store *storage.Store, result AuditResult) ([]byte, error) {
	body, err := json.Marshal(result.Data)
	if fence := store.FenceManagedAccountRelease(ctx, result.Release, result.targets); fence != nil {
		return nil, fence
	}
	if err != nil {
		return nil, err
	}
	if len(body) > AuditResponseLimit {
		return nil, ErrAuditResponseTooLarge
	}
	return body, nil
}
