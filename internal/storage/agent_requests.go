package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/RCooLeR/Pressprout/internal/machineops"
	"github.com/google/uuid"
)

var (
	ErrAgentInboxFull    = fmt.Errorf("%w: agent approval inbox full", ErrConflict)
	ErrAgentDraftChanged = fmt.Errorf("%w: agent draft revision changed", ErrConflict)
)

const (
	// AgentRequestLifetime is how long a request waits in the approval inbox.
	AgentRequestLifetime        = 7 * 24 * time.Hour
	MaxAgentRequestArguments    = 65536
	agentRequestConnectionLimit = 50
	agentRequestSiteLimit       = 1000
)

// AgentRequest is one entry of the approval inbox: an operation an agent
// asked to run for its user, waiting for a person who holds its capability.
type AgentRequest struct {
	ID           uuid.UUID       `json:"id"`
	ConnectionID uuid.UUID       `json:"connection_id"`
	ActorID      uuid.UUID       `json:"actor_id"`
	Account      string          `json:"account"`
	ClientName   string          `json:"client_name"`
	Operation    string          `json:"operation"`
	ContentID    uuid.UUID       `json:"content_id"`
	Locale       string          `json:"locale"`
	Title        string          `json:"title,omitempty"`
	Arguments    json.RawMessage `json:"arguments"`
	Status       string          `json:"status"`
	CreatedAt    time.Time       `json:"created_at"`
	ExpiresAt    time.Time       `json:"expires_at"`
	DecidedAt    *time.Time      `json:"decided_at,omitempty"`
	DecidedBy    string          `json:"decided_by,omitempty"`
	Outcome      string          `json:"outcome,omitempty"`
	// CanDecide is true when the reading desk user may approve or reject it.
	CanDecide bool `json:"can_decide"`
	// Unprepared lists the pictures that visitors would not see. Only the answer
	// to a new publication or schedule request has it; it is not stored.
	Unprepared []UnpreparedPicture `json:"-"`
}

const PublicationUnconfirmed = "Publication may have changed. Check the article before retrying."

const agentRequestColumns = "r.request_id,r.connection_id,r.actor_id,u.username,r.client_name,r.operation,r.content_id,r.locale,r.arguments,r.status,r.created_at,r.expires_at,r.decided_at,d.username,r.outcome"
const agentRequestFrom = " FROM agent_requests r LEFT JOIN site_users u ON u.site_id=r.site_id AND u.user_id=r.actor_id LEFT JOIN site_users d ON d.site_id=r.site_id AND d.user_id=r.decided_by"

func scanAgentRequest(scan func(...any) error, now time.Time) (AgentRequest, error) {
	var r AgentRequest
	var account, decider, outcome sql.NullString
	var arguments string
	var decided sql.NullTime
	if err := scan(&r.ID, &r.ConnectionID, &r.ActorID, &account, &r.ClientName, &r.Operation, &r.ContentID, &r.Locale, &arguments, &r.Status, &r.CreatedAt, &r.ExpiresAt, &decided, &decider, &outcome); err != nil {
		return AgentRequest{}, err
	}
	r.Account, r.DecidedBy, r.Outcome = account.String, decider.String, outcome.String
	r.Arguments = json.RawMessage(arguments)
	r.CreatedAt, r.ExpiresAt = r.CreatedAt.UTC(), r.ExpiresAt.UTC()
	if decided.Valid {
		t := decided.Time.UTC()
		r.DecidedAt = &t
	}
	// The approving actor claims a request before running the operation.
	// An interrupted attempt has no receipt and cannot prove success.
	if r.Status == "approved" && !outcome.Valid {
		r.Status = "unconfirmed"
		if r.Operation == "publish" || r.Operation == "unpublish" {
			r.Outcome = PublicationUnconfirmed
		}
	}
	if r.Status == "pending" && !now.Before(r.ExpiresAt) {
		r.Status = "expired"
	}
	return r, nil
}

// agentRequestCapability is the capability a person needs to decide a request.
func agentRequestCapability(operation string) string {
	if capName, ok := agentSiteApprovalOperations[operation]; ok {
		return capName
	}
	definition, _ := machineops.Lookup(operation)
	return definition.Capability
}

// allowsAgentRequest reports whether acc may request or decide an approval
// inbox entry for operation and target. When a content item has been purged
// (target.gardenID == uuid.Nil for an article operation), only site-wide grants
// may decide it.
func allowsAgentRequest(acc Access, operation string, target Target) bool {
	need := Capability(agentRequestCapability(operation))
	if agentSiteApprovalOperations[operation] != "" {
		return acc.Site(need)
	}
	if target.gardenID == uuid.Nil {
		return acc.Site(need)
	}
	return acc.Item(need, target)
}

// CreateAgentRequest puts an agent's publication, scheduling, trashing, or
// high-impact site mutation call into the approval inbox. The connection must
// be live, hold the operation's capability and lack direct execution.
func (s *Store) CreateAgentRequest(ctx context.Context, a RemoteMCPAuthority, operation string, content uuid.UUID, arguments json.RawMessage) (AgentRequest, error) {
	siteOp := agentSiteApprovalOperations[operation] != ""
	if !agentApprovalOperations[operation] || (!siteOp && content == uuid.Nil) || (siteOp && content != uuid.Nil) || len(arguments) < 2 || len(arguments) > MaxAgentRequestArguments || !utf8.Valid(arguments) || !json.Valid(arguments) {
		return AgentRequest{}, ErrInvalid
	}
	var out AgentRequest
	err := s.runWrite(ctx, func(tx *sql.Tx) error {
		// The schedule is locked before the credential, as in lockScheduleOperation.
		var prior PublicationSchedule
		if operation == "schedule" || operation == "cancelSchedule" || operation == "trashArticle" {
			var err error
			if prior, err = s.scheduleBase(ctx, tx, a.SiteID, content); err != nil {
				return err
			}
		}
		acc, deadline, g, err := s.lockAgentConnection(ctx, tx, a)
		if err != nil {
			return remoteMCPEditorialError(err)
		}
		if g.direct {
			return ErrConflict
		}
		locale := ""
		var unprepared []UnpreparedPicture
		if siteOp {
			if !acc.Site(Capability(agentRequestCapability(operation))) {
				return ErrForbidden
			}
		} else {
			status, err := s.contentStatus(ctx, tx, a.SiteID, content)
			if err != nil {
				return err
			}
			if (operation != "trashArticle" && status.Trashed) || !acc.Item(Capability(agentRequestCapability(operation)), status.Target()) {
				return ErrForbidden
			}
			// The person approving sees the current draft: an agent may only ask to
			// publish or schedule exactly that revision.
			if revision, ok := requestedRevision(operation, arguments); ok && revision != status.DraftRevision {
				return ErrAgentDraftChanged
			}
			if err := s.tryAgentRequest(ctx, tx, a.SiteID, g.actor, acc, status, prior, operation, arguments); err != nil {
				return err
			}
			if revision, ok := requestedRevision(operation, arguments); ok {
				if unprepared, err = s.unpreparedPictures(ctx, tx, a.SiteID, content, revision, acc); err != nil {
					return err
				}
			}
			locale = status.Locale
		}
		now := s.now().UTC().Truncate(time.Microsecond)
		var connection, total int
		if err := tx.QueryRowContext(ctx, s.bind("SELECT COUNT(CASE WHEN connection_id=? THEN 1 END),COUNT(*) FROM agent_requests WHERE site_id=? AND status='pending' AND expires_at>?"), s.id(g.id), s.id(a.SiteID), now).Scan(&connection, &total); err != nil {
			return err
		}
		limits := s.Limits()
		if connection >= limits.AgentInboxPerConnection || total >= limits.AgentInboxPerSite {
			return ErrAgentInboxFull
		}
		id := uuid.New()
		expires := now.Add(limits.AgentRequestLifetime())
		if _, err := tx.ExecContext(ctx, s.bind("INSERT INTO agent_requests(site_id,request_id,connection_id,actor_id,client_name,operation,content_id,locale,arguments,status,created_at,expires_at) VALUES(?,?,?,?,?,?,?,?,?,'pending',?,?)"),
			s.id(a.SiteID), s.id(id), s.id(g.id), s.id(g.actor), g.client, operation, s.id(content), locale, string(arguments), now, expires); err != nil {
			return err
		}
		out = AgentRequest{ID: id, ConnectionID: g.id, ActorID: g.actor, ClientName: g.client, Operation: operation, ContentID: content, Locale: locale, Arguments: arguments, Status: "pending", CreatedAt: now, ExpiresAt: expires, Unprepared: unprepared}
		if !s.now().Before(deadline) {
			return ErrEditorialCredentials
		}
		return nil
	})
	if err != nil {
		return AgentRequest{}, err
	}
	return out, nil
}

// requestedRevision reads the revision a publish or schedule request names.
func requestedRevision(operation string, arguments json.RawMessage) (int64, bool) {
	if operation != "publish" && operation != "schedule" {
		return 0, false
	}
	var in struct {
		Revision *int64 `json:"revision"`
	}
	if json.Unmarshal(arguments, &in) != nil || in.Revision == nil {
		return 0, operation == "publish"
	}
	return *in.Revision, true
}

// tryAgentRequest runs a requested operation on an article and takes it back,
// so that an agent learns at once what cannot work. It runs the code of the
// real operation instead of a copy of its rules. Approval runs it again.
func (s *Store) tryAgentRequest(ctx context.Context, tx *sql.Tx, site, actor uuid.UUID, acc Access, status ContentStatus, prior PublicationSchedule, operation string, arguments json.RawMessage) error {
	var in struct {
		IfMatch            string `json:"if_match"`
		ExpectedGeneration int64  `json:"expected_generation"`
		ScheduleInput
	}
	if json.Unmarshal(arguments, &in) != nil {
		return ErrInvalid
	}
	if operation == "cancelSchedule" {
		if prior.State != "pending" {
			return fmt.Errorf("%w: this article has no waiting schedule", ErrConflict)
		}
	} else if in.IfMatch != fmt.Sprintf(`"%d"`, status.Version) {
		return ErrConflict
	}
	in.PublicationChange = PublicationChange{SiteID: site, ContentID: status.ContentID, ActorID: actor, ExpectedVersion: status.Version}
	in.HostID = status.GardenID
	if _, err := tx.ExecContext(ctx, "SAVEPOINT agent_request"); err != nil {
		return err
	}
	switch operation {
	case "cancelSchedule":
		if _, err := s.cancelScheduleLocked(ctx, tx, prior, in.ExpectedGeneration); err != nil {
			return err
		}
	case "trashArticle":
		if status.Trashed {
			return fmt.Errorf("%w: this article is in the trash already", ErrConflict)
		}
		var trashed ContentStatus
		var event uuid.UUID
		if err := s.setTrashTx(ctx, tx, in.PublicationChange, true, prior, &trashed, &event); errors.Is(err, errScheduleAppeared) {
			return ErrConflict
		} else if err != nil {
			return err
		}
	case "unpublish":
		if status.PublishedRevision == nil {
			return fmt.Errorf("%w: this article is not published", ErrConflict)
		}
		t, err := s.lockPublication(ctx, tx, in.PublicationChange)
		if err != nil {
			return err
		}
		if _, err := s.unpublishLocked(ctx, tx, t, *status.PublishedRevision); err != nil {
			return err
		}
	case "schedule":
		in.ScheduleInput.ExpectedGeneration = in.ExpectedGeneration
		if err := s.normalizeSchedule(&in.ScheduleInput); err != nil {
			return err
		}
		if _, err := s.schedulePublication(ctx, tx, in.ScheduleInput, prior, acc); err != nil {
			return err
		}
	case "publish":
		path, err := normalizedPublishPath(in.PublishInput)
		if err != nil {
			return err
		}
		t, err := s.lockPublication(ctx, tx, in.PublicationChange)
		if err != nil {
			return err
		}
		if err := s.publishLocked(ctx, tx, in.PublishInput, path, t, &PublishedItem{}, nil); err != nil {
			return err
		}
	}
	_, err := tx.ExecContext(ctx, "ROLLBACK TO SAVEPOINT agent_request")
	return err
}

// expireConnectionRequests ends the waiting requests of connections being
// revoked, so nothing queued by a revoked connection can still be approved.
func (s *Store) expireConnectionRequests(ctx context.Context, tx *sql.Tx, site uuid.UUID, predicate string, value any) error {
	now := s.now().UTC().Truncate(time.Microsecond)
	_, err := tx.ExecContext(ctx, s.bind("UPDATE agent_requests SET status='expired',decided_at=?,outcome='connection_revoked' WHERE site_id=? AND status='pending' AND connection_id IN (SELECT connection_id FROM agent_connections WHERE site_id=? AND revoked_at IS NULL AND "+predicate+")"), now, s.id(site), s.id(site), value)
	return err
}

// AgentRequestForConnection reads a request the same agent connection made.
func (s *Store) AgentRequestForConnection(ctx context.Context, a RemoteMCPAuthority, id uuid.UUID) (AgentRequest, error) {
	if id == uuid.Nil {
		return AgentRequest{}, ErrInvalid
	}
	var out AgentRequest
	err := s.runWrite(ctx, func(tx *sql.Tx) error {
		_, _, g, err := s.lockAgentConnection(ctx, tx, a)
		if err != nil {
			return remoteMCPEditorialError(err)
		}
		row := tx.QueryRowContext(ctx, s.bind("SELECT "+agentRequestColumns+agentRequestFrom+" WHERE r.site_id=? AND r.request_id=? AND r.connection_id=?"), s.id(a.SiteID), s.id(id), s.id(g.id))
		out, err = scanAgentRequest(row.Scan, s.now().UTC())
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		return err
	})
	return out, err
}

// ListAgentRequests lists the approval inbox for a desk user, newest first.
// A user who may publish sees the requests in their reach; anyone else sees
// the requests their own agents made. status is "pending" or empty for all.
func (s *Store) ListAgentRequests(ctx context.Context, a EditorialAuthority, status string, before uuid.UUID, limit int) ([]AgentRequest, bool, error) {
	if (status != "" && status != "pending") || limit < 1 || limit > 100 {
		return nil, false, ErrInvalid
	}
	items := []AgentRequest{}
	more := false
	err := s.runWrite(ctx, func(tx *sql.Tx) error {
		grant, expiry, err := s.lockDeskSession(ctx, tx, a)
		if err != nil {
			return err
		}
		now := s.now().UTC()
		where := "r.site_id=?"
		args := []any{s.id(a.SiteID)}
		acc := grant.Access()
		// Scope visibility per operation capability to match allowsAgentRequest
		// so a themes-only user cannot read unpublished draft titles from
		// publish/settings requests, while trash/publish managers see requests
		// they are authorized to decide.
		visClauses := []string{"r.actor_id=?"}
		visArgs := []any{s.id(a.ActorID)}
		if acc.Site(CapThemes) {
			visClauses = append(visClauses, "r.operation='saveSiteDesign'")
		}
		if acc.Site(CapSettings) {
			visClauses = append(visClauses, "r.operation IN ('purgeCache','createContentType','updateContentTypeSchema')")
		}
		addArticleOpVis := func(opsSQL string, need Capability) {
			reach := acc.Reach(need)
			if reach.Empty() {
				return
			}
			if acc.Site(need) {
				visClauses = append(visClauses, "r.operation IN ("+opsSQL+")")
				return
			}
			if clause, reachArgs := s.reachWhereCols(reach, "i.garden_id", "COALESCE(i.locale,r.locale)", "i.type_id", "i.owner_id"); clause != "" {
				visClauses = append(visClauses, "(r.operation IN ("+opsSQL+") AND i.garden_id IS NOT NULL AND "+clause+")")
				visArgs = append(visArgs, reachArgs...)
			} else {
				visClauses = append(visClauses, "(r.operation IN ("+opsSQL+") AND i.garden_id IS NOT NULL)")
			}
		}
		addArticleOpVis("'publish','unpublish','schedule','cancelSchedule'", CapPublish)
		addArticleOpVis("'trashArticle'", CapTrash)
		where += " AND (" + strings.Join(visClauses, " OR ") + ")"
		args = append(args, visArgs...)
		if status == "pending" {
			where += " AND r.status='pending' AND r.expires_at>?"
			args = append(args, now)
		}
		if before != uuid.Nil {
			where += " AND (r.created_at<(SELECT created_at FROM agent_requests WHERE site_id=? AND request_id=?) OR (r.created_at=(SELECT created_at FROM agent_requests WHERE site_id=? AND request_id=?) AND r.request_id<?))"
			args = append(args, s.id(a.SiteID), s.id(before), s.id(a.SiteID), s.id(before), s.id(before))
		}
		rows, err := tx.QueryContext(ctx, s.bind("SELECT "+agentRequestColumns+",t.title,i.garden_id,i.type_id,i.owner_id"+agentRequestFrom+
			" LEFT JOIN content_items i ON i.site_id=r.site_id AND i.content_id=r.content_id LEFT JOIN article_revisions t ON t.content_id=i.content_id AND t.revision=i.draft_revision AND t.type_id=i.type_id WHERE "+where+" ORDER BY r.created_at DESC,r.request_id DESC LIMIT ?"), append(args, limit+1)...)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var title sql.NullString
			var gardenID, typeID, ownerID uuid.NullUUID
			item, err := scanAgentRequest(func(dest ...any) error { return rows.Scan(append(dest, &title, &gardenID, &typeID, &ownerID)...) }, now)
			if err != nil {
				return err
			}
			if len(items) == limit {
				more = true
				break
			}
			item.Title = title.String
			item.CanDecide = item.Status == "pending" && allowsAgentRequest(acc, item.Operation, TargetFor(gardenID.UUID, item.Locale, typeID.UUID, ownerID.UUID))
			items = append(items, item)
		}
		if err := rows.Err(); err != nil {
			return err
		}
		if !s.now().Before(expiry) {
			return ErrEditorialCredentials
		}
		return nil
	})
	if err != nil {
		return nil, false, err
	}
	return items, more, nil
}

// ReadAgentRequestDecision reads a pending request that the desk user may
// decide. The approval itself runs the operation with the user's own session
// authority, so every native rule applies again.
func (s *Store) ReadAgentRequestDecision(ctx context.Context, a EditorialAuthority, id uuid.UUID) (AgentRequest, error) {
	if id == uuid.Nil {
		return AgentRequest{}, ErrInvalid
	}
	var out AgentRequest
	err := s.runWrite(ctx, func(tx *sql.Tx) error {
		grant, expiry, err := s.lockDeskSession(ctx, tx, a)
		if err != nil {
			return err
		}
		row := tx.QueryRowContext(ctx, s.bind("SELECT "+agentRequestColumns+",i.garden_id,i.type_id,i.owner_id"+agentRequestFrom+
			" LEFT JOIN content_items i ON i.site_id=r.site_id AND i.content_id=r.content_id WHERE r.site_id=? AND r.request_id=?"), s.id(a.SiteID), s.id(id))
		var gardenID, typeID, ownerID uuid.NullUUID
		out, err = scanAgentRequest(func(dest ...any) error { return row.Scan(append(dest, &gardenID, &typeID, &ownerID)...) }, s.now().UTC())
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if out.Status != "pending" {
			return ErrConflict
		}
		if !allowsAgentRequest(grant.Access(), out.Operation, TargetFor(gardenID.UUID, out.Locale, typeID.UUID, ownerID.UUID)) {
			return ErrForbidden
		}
		var revoked bool
		if err := tx.QueryRowContext(ctx, s.bind("SELECT EXISTS(SELECT 1 FROM agent_connections WHERE site_id=? AND connection_id=? AND revoked_at IS NULL)"), s.id(a.SiteID), s.id(out.ConnectionID)).Scan(&revoked); err != nil {
			return err
		}
		if !revoked {
			return ErrConflict
		}
		if !s.now().Before(expiry) {
			return ErrEditorialCredentials
		}
		return nil
	})
	return out, err
}

// DecideAgentRequest records a decision on a still pending request:
// "approved" or "failed" after running it, or "rejected".
func (s *Store) DecideAgentRequest(ctx context.Context, a EditorialAuthority, id uuid.UUID, status, outcome string) error {
	if id == uuid.Nil || (status != "approved" && status != "failed" && status != "rejected") {
		return ErrInvalid
	}
	outcome = strings.ToValidUTF8(outcome, "")
	if len(outcome) > 512 {
		outcome = outcome[:512]
		for !utf8.ValidString(outcome) {
			outcome = outcome[:len(outcome)-1]
		}
	}
	return s.runWrite(ctx, func(tx *sql.Tx) error {
		grant, expiry, err := s.lockDeskSession(ctx, tx, a)
		if err != nil {
			return err
		}
		var operation, locale string
		var contentID uuid.UUID
		err = tx.QueryRowContext(ctx, s.bind("SELECT operation,locale,content_id FROM agent_requests WHERE site_id=? AND request_id=? AND status='pending' FOR UPDATE"), s.id(a.SiteID), s.id(id)).Scan(&operation, &locale, &contentID)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrConflict
		}
		if err != nil {
			return err
		}
		var target Target
		if contentID != uuid.Nil {
			var gardenID, typeID, ownerID uuid.UUID
			itemErr := tx.QueryRowContext(ctx, s.bind("SELECT garden_id,type_id,owner_id FROM content_items WHERE site_id=? AND content_id=?"), s.id(a.SiteID), s.id(contentID)).Scan(&gardenID, &typeID, &ownerID)
			if itemErr != nil && !errors.Is(itemErr, sql.ErrNoRows) {
				return itemErr
			}
			if itemErr == nil {
				target = TargetFor(gardenID, locale, typeID, ownerID)
			}
		}
		if !allowsAgentRequest(grant.Access(), operation, target) {
			return ErrForbidden
		}
		now := s.now().UTC().Truncate(time.Microsecond)
		if _, err := tx.ExecContext(ctx, s.bind("UPDATE agent_requests SET status=?,decided_at=?,decided_by=?,outcome=? WHERE site_id=? AND request_id=? AND status='pending'"), status, now, s.id(a.ActorID), nullableText(outcome), s.id(a.SiteID), s.id(id)); err != nil {
			return err
		}
		if !s.now().Before(expiry) {
			return ErrEditorialCredentials
		}
		return nil
	})
}

// FinishAgentRequest records how an approved request ran: it stays approved
// with its outcome, or becomes failed. Only the person who approved it
// records the outcome.
func (s *Store) FinishAgentRequest(ctx context.Context, a EditorialAuthority, id uuid.UUID, succeeded bool, outcome string) error {
	if id == uuid.Nil || a.Kind != EditorialSession {
		return ErrInvalid
	}
	outcome = strings.ToValidUTF8(outcome, "")
	if len(outcome) > 512 {
		outcome = outcome[:512]
		for !utf8.ValidString(outcome) {
			outcome = outcome[:len(outcome)-1]
		}
	}
	status := "approved"
	if !succeeded {
		status = "failed"
	}
	if outcome == "" {
		outcome = status
	}
	// Recording the outcome of an already-executed request runs directly
	// outside runWrite so it completes even if the session has since ended.
	result, err := s.db.ExecContext(ctx, s.bind("UPDATE agent_requests SET status=?,outcome=? WHERE site_id=? AND request_id=? AND status='approved' AND outcome IS NULL AND decided_by=?"), status, nullableText(outcome), s.id(a.SiteID), s.id(id), s.id(a.ActorID))
	if err != nil {
		return err
	}
	if n, err := result.RowsAffected(); err != nil || n != 1 {
		return errors.Join(ErrConflict, err)
	}
	return nil
}

// ExpireAgentRequests marks overdue pending requests expired and removes
// decided ones older than their lifetime. A site holds at most a bounded
// number of pending requests.
func (s *Store) ExpireAgentRequests(ctx context.Context, site uuid.UUID) (int, error) {
	if site == uuid.Nil {
		return 0, ErrInvalid
	}
	changed := 0
	err := s.runWrite(ctx, func(tx *sql.Tx) error {
		now := s.now().UTC().Truncate(time.Microsecond)
		result, err := tx.ExecContext(ctx, s.bind("UPDATE agent_requests SET status='expired',decided_at=?,outcome='expired' WHERE site_id=? AND status='pending' AND expires_at<=?"), now, s.id(site), now)
		if err != nil {
			return err
		}
		n, err := result.RowsAffected()
		if err != nil {
			return err
		}
		removed, err := tx.ExecContext(ctx, s.bind("DELETE FROM agent_requests WHERE site_id=? AND status<>'pending' AND decided_at<=?"), s.id(site), now.Add(-s.Limits().AgentRequestLifetime()))
		if err != nil {
			return err
		}
		m, err := removed.RowsAffected()
		changed = int(n + m)
		return err
	})
	return changed, err
}
