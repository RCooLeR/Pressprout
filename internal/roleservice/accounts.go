package roleservice

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"strconv"
	"strings"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/storage"
	"github.com/google/uuid"
)

const MaxAccountCountRoles = 1024

var ErrAccountCountTooLarge = errors.New("account count role limit exceeded")

type Account struct {
	UserID                 uuid.UUID       `json:"user_id"`
	Username               string          `json:"username"`
	DisplayName            string          `json:"display_name,omitempty"`
	Role                   string          `json:"role"`
	Locale                 string          `json:"locale,omitempty"`
	Grants                 []storage.Grant `json:"grants"`
	Version                int64           `json:"version"`
	Authenticator          bool            `json:"authenticator"`
	LinkedSignIn           bool            `json:"linked_sign_in"`
	ActiveSessions         *int            `json:"active_sessions,omitempty"`
	ActivePersonalKeys     *int            `json:"active_personal_keys,omitempty"`
	ActiveAgentConnections *int            `json:"active_agent_connections,omitempty"`
}
type AccountPage struct {
	Items []Account `json:"items"`
	Next  string    `json:"next,omitempty"`
}
type AccountCount struct {
	Role  string `json:"role"`
	Count int64  `json:"count"`
}
type AccountCounts struct {
	Total int64          `json:"total"`
	Roles []AccountCount `json:"roles"`
}
type AccountResult struct {
	targets []uuid.UUID
	Data    any
	Version int64
	Release storage.OperationRelease
}
type AccountQuery struct {
	After, Prefix, Role, Search string
	Limit                       int
}

func accountView(u storage.ManagedSiteUser, strict bool) Account {
	if strict {
		u.DisplayName = ""
	}
	grants := u.Grants
	if grants == nil {
		grants = []storage.Grant{}
	}
	return Account{
		DisplayName:            u.DisplayName,
		UserID:                 u.UserID,
		Username:               u.Username,
		Role:                   u.Role,
		Locale:                 u.Locale,
		Grants:                 grants,
		Version:                u.Version,
		Authenticator:          u.Authenticator,
		LinkedSignIn:           u.LinkedSignIn,
		ActiveSessions:         u.ActiveSessions,
		ActivePersonalKeys:     u.ActivePersonalKeys,
		ActiveAgentConnections: u.ActiveAgentConnections,
	}
}
func ParseAccountQuery(op, raw string, strict bool) (AccountQuery, error) {
	invalid := func(category, detail string) (AccountQuery, error) {
		return AccountQuery{}, &QueryError{category, detail}
	}
	out := AccountQuery{Limit: 50}
	if op != "listManagedUsers" && op != "countManagedUsers" && op != "getManagedUser" {
		return out, storage.ErrInvalid
	}
	if op == "getManagedUser" && !strict {
		return out, nil
	}
	if op == "countManagedUsers" && strict && raw != "" {
		return invalid("query", "Account counts do not accept query parameters.")
	}
	values, err := url.ParseQuery(raw)
	if len(raw) > 8192 || err != nil {
		return invalid("query", "Invalid user management query parameters.")
	}
	for k, v := range values {
		allow := op != "getManagedUser" && k == "limit" || op == "listManagedUsers" && (k == "after" || k == "prefix" || k == "role" || !strict && k == "q")
		if !allow || len(v) != 1 || v[0] == "" {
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
	out.After, out.Prefix, out.Role = values.Get("after"), values.Get("prefix"), values.Get("role")
	out.Search = values.Get("q")
	if !storage.ValidStaffName(out.Search) {
		return invalid("search", "Use up to 128 characters without control characters.")
	}
	if values.Has("after") && (!access.ValidUsername(out.After) || out.After != strings.ToLower(out.After)) {
		return invalid("cursor", "Invalid username cursor.")
	}
	if len(out.Prefix) > 64 {
		return invalid("prefix", "Use at most 64 printable ASCII characters in a username prefix.")
	}
	for _, c := range out.Prefix {
		if c < ' ' || c > '~' {
			return invalid("prefix", "Use at most 64 printable ASCII characters in a username prefix.")
		}
	}
	if out.Role != "" && out.Role != "admin" && out.Role != "editor" && out.Role != "publisher" && out.Role != "translator" &&
		out.Role != "viewer" && out.Role != "author" && out.Role != "reviewer" && out.Role != "garden_admin" && !storage.IsCustomRole(out.Role) {
		return invalid("role", "Use a built-in role or a custom:<name> role.")
	}
	return out, nil
}
func ReadAccounts(ctx context.Context, store *storage.Store, a storage.OperationAuthority, op, raw string, id uuid.UUID, strict bool) (AccountResult, error) {
	proof, err := store.PrepareSiteOperation(ctx, a, op)
	if err != nil {
		return AccountResult{}, err
	}
	fail := func(err error) (AccountResult, error) {
		if fence := store.FenceOperationRelease(ctx, proof); fence != nil {
			return AccountResult{}, fence
		}
		return AccountResult{}, err
	}
	query, err := ParseAccountQuery(op, raw, strict)
	if err != nil {
		return fail(err)
	}
	actor := proof.ActorID()
	if actor == uuid.Nil {
		return fail(storage.ErrEditorialCredentials)
	}
	result := AccountResult{Release: proof}
	switch op {
	case "listManagedUsers":
		users, err := store.QueryManagedSiteUsers(ctx, a.SiteID, actor, storage.ManagedUserQuery{After: query.After, Prefix: query.Prefix, Role: query.Role, Search: query.Search}, query.Limit+1)
		if err != nil {
			return fail(err)
		}
		page := AccountPage{Items: make([]Account, 0, min(query.Limit, len(users)))}
		result.targets = []uuid.UUID{}
		if len(users) > query.Limit {
			page.Next = users[query.Limit-1].Username
			users = users[:query.Limit]
		}
		for _, u := range users {
			page.Items = append(page.Items, accountView(u, strict))
			result.targets = append(result.targets, u.UserID)
		}
		result.Data = page
	case "countManagedUsers":
		counts, err := store.ManagedSiteUserCountsBounded(ctx, a.SiteID, actor, MaxAccountCountRoles+1)
		if err != nil {
			return fail(err)
		}
		out, err := accountCounts(counts)
		if err != nil {
			return fail(err)
		}
		result.Data = out
	case "getManagedUser":
		if id == uuid.Nil {
			return fail(storage.ErrInvalid)
		}
		u, err := store.ReadManagedSiteUser(ctx, a.SiteID, actor, id)
		if err != nil {
			return fail(err)
		}
		result.Data = accountView(u, strict)
		result.Version = u.Version
		result.targets = []uuid.UUID{u.UserID}
	}
	return result, nil
}
func EncodeAccountsAndFence(ctx context.Context, store *storage.Store, result AccountResult) ([]byte, error) {
	body, err := json.Marshal(result.Data)
	var fence error
	if result.targets != nil {
		fence = store.FenceManagedAccountRelease(ctx, result.Release, result.targets)
	} else {
		fence = store.FenceOperationRelease(ctx, result.Release)
	}
	if fence != nil {
		return nil, fence
	}
	if err != nil {
		return nil, err
	}
	if len(body) > ResponseLimit {
		return nil, ErrAccountCountTooLarge
	}
	return body, nil
}

func accountCounts(counts []storage.ManagedRoleCount) (AccountCounts, error) {
	if len(counts) > MaxAccountCountRoles {
		return AccountCounts{}, ErrAccountCountTooLarge
	}
	out := AccountCounts{Roles: make([]AccountCount, 0, len(counts))}
	for _, c := range counts {
		out.Total += c.Count
		out.Roles = append(out.Roles, AccountCount{Role: c.Role, Count: c.Count})
	}
	return out, nil
}
