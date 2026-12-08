package storage

import (
	"context"
	"database/sql"
	"errors"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/builtinmodules"
)

// Editing presence shows who has an article open in the desk, where they are and which places
// they hold, and which integration key or agent saved it last. It never holds field values: a
// path names a place (a block or field occurrence ID), not its content. Rows are short leases
// that every instance reads by polling, so presence works on every engine and across instances
// without engine-specific notifications.

const (
	// EditingDesk is an editor tab in the desk; EditingKey an integration key; EditingAgent a
	// remote MCP client acting for a user.
	EditingDesk  = "desk"
	EditingKey   = "key"
	EditingAgent = "agent"

	// EditingArticlePath is the whole-article lock that exclusive editing enforces.
	EditingArticlePath = "article"

	// EditingPresenceLease is how long a desk tab stays present without a heartbeat.
	EditingPresenceLease = 45 * time.Second
	// EditingHeartbeat is how often an open desk tab renews its presence.
	EditingHeartbeat = 15 * time.Second
	// EditingLockLease is how long a lock lasts after its last renewal.
	EditingLockLease = 60 * time.Second
	// EditingSaveLease is how long a key or agent stays listed after it saved.
	EditingSaveLease = 2 * time.Minute

	maxEditingTabsPerSession = 8
	maxEditingStatesPerRead  = 100
)

var (
	// ErrEditingLocked refuses a new draft revision while another account holds the article in
	// exclusive editing.
	ErrEditingLocked   = errors.New("article is locked for exclusive editing")
	editingPathPattern = regexp.MustCompile(`^(?:title|slug|article|block:[A-Za-z0-9_-]{1,64}|value:[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12})$`)
)

// ValidEditingPath reports whether a focus or lock path names a place in a draft:
// title, slug, article, block:<block ID> or value:<field occurrence ID>.
func ValidEditingPath(path string) bool { return editingPathPattern.MatchString(path) }

// EditingPresence is one editor tab, integration key or agent present on an article.
type EditingPresence struct {
	PresenceID uuid.UUID `json:"presence_id"`
	ActorID    uuid.UUID `json:"actor_id"`
	// Name is the account's username; empty for an erased account.
	Name string `json:"name"`
	Kind string `json:"kind"`
	// Client is the integration key name or the agent's client ID.
	Client string `json:"client,omitempty"`
	Focus  string `json:"focus,omitempty"`
	// SavedRevision is the draft revision a key or agent saved.
	SavedRevision int64     `json:"saved_revision,omitempty"`
	ExpiresAt     time.Time `json:"expires_at"`
}

// EditingLock is one place held by an editor tab.
type EditingLock struct {
	Path       string    `json:"path"`
	PresenceID uuid.UUID `json:"presence_id"`
	ActorID    uuid.UUID `json:"actor_id"`
	// TakenFrom is the presence that held the place before a take-over.
	TakenFrom *uuid.UUID `json:"taken_from,omitempty"`
	ExpiresAt time.Time  `json:"expires_at"`
}

// EditingLockHeld reports the presence that holds a place another tab asked for.
type EditingLockHeld struct {
	Lock   EditingLock
	Holder EditingPresence
}

func (e *EditingLockHeld) Error() string { return "the place is held by another editor" }

// EditingState is what one poll reads for one article: its version, the draft revision and the
// account that saved it, and the live presence and locks.
type EditingState struct {
	ContentID     uuid.UUID
	Locale        string
	Trashed       bool
	Version       int64
	DraftRevision int64
	EditorID      uuid.UUID
	EditorName    string
	// EditorAgent names the agent that saved the draft revision for EditorID, if one did.
	EditorAgent string
	Presence    []EditingPresence
	Locks       []EditingLock
}

// EditingSettings is the site's editing policy. Version zero is the default before a save.
type EditingSettings struct {
	Version   int64 `json:"version"`
	Exclusive bool  `json:"exclusive_editing"`
}

// EditingSession identifies the desk session a presence belongs to.
type EditingSession struct {
	SiteID, ContentID, ActorID uuid.UUID
	Digest                     [32]byte
}

func (e EditingSession) valid() bool {
	return e.SiteID != uuid.Nil && e.ContentID != uuid.Nil && e.ActorID != uuid.Nil && e.Digest != [32]byte{}
}

func (s *Store) editingNow() time.Time { return s.now().UTC().Truncate(time.Microsecond) }

// JoinEditing adds a desk tab's presence to an article that is in the site and not trashed.
// A session keeps at most eight tabs per article; joining a ninth retires its oldest.
func (s *Store) JoinEditing(ctx context.Context, e EditingSession) (EditingPresence, error) {
	if !e.valid() {
		return EditingPresence{}, ErrInvalid
	}
	id, err := s.newID()
	if err != nil {
		return EditingPresence{}, err
	}
	now := s.editingNow()
	presence := EditingPresence{PresenceID: id, ActorID: e.ActorID, Kind: EditingDesk, ExpiresAt: now.Add(EditingPresenceLease)}
	err = s.runWrite(ctx, func(tx *sql.Tx) error {
		var trashed bool
		err := tx.QueryRowContext(ctx, s.bind("SELECT trashed FROM content_items WHERE site_id=? AND content_id=? FOR UPDATE"), s.id(e.SiteID), s.id(e.ContentID)).Scan(&trashed)
		if errors.Is(err, sql.ErrNoRows) || err == nil && trashed {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, s.bind("DELETE FROM editing_presence WHERE content_id=? AND expires_at<=?"), s.id(e.ContentID), now); err != nil {
			return err
		}
		rows, err := tx.QueryContext(ctx, s.bind("SELECT presence_id FROM editing_presence WHERE content_id=? AND session_digest=? ORDER BY expires_at DESC"), s.id(e.ContentID), e.Digest[:])
		if err != nil {
			return err
		}
		var tabs []uuid.UUID
		for rows.Next() {
			var tab uuid.UUID
			if err = rows.Scan(&tab); err != nil {
				rows.Close()
				return err
			}
			tabs = append(tabs, tab)
		}
		if err = errors.Join(rows.Err(), rows.Close()); err != nil {
			return err
		}
		for _, tab := range tabs[min(len(tabs), maxEditingTabsPerSession-1):] {
			if _, err = tx.ExecContext(ctx, s.bind("DELETE FROM editing_presence WHERE presence_id=?"), s.id(tab)); err != nil {
				return err
			}
		}
		if err = tx.QueryRowContext(ctx, s.bind("SELECT COALESCE(username,'') FROM site_users WHERE site_id=? AND user_id=?"), s.id(e.SiteID), s.id(e.ActorID)).Scan(&presence.Name); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return ErrNotFound
			}
			return err
		}
		_, err = tx.ExecContext(ctx, s.bind(`INSERT INTO editing_presence (presence_id,site_id,content_id,actor_id,actor_kind,session_digest,expires_at)
			VALUES (?,?,?,?,?,?,?)`), s.id(id), s.id(e.SiteID), s.id(e.ContentID), s.id(e.ActorID), EditingDesk, e.Digest[:], presence.ExpiresAt)
		return err
	})
	if err != nil {
		return EditingPresence{}, err
	}
	return presence, nil
}

// TouchEditing renews a desk tab's presence and records where it is; an empty focus clears it.
// An expired or foreign presence is ErrNotFound: the tab joins again.
func (s *Store) TouchEditing(ctx context.Context, e EditingSession, presence uuid.UUID, focus string) (time.Time, error) {
	if !e.valid() || presence == uuid.Nil || focus != "" && !ValidEditingPath(focus) {
		return time.Time{}, ErrInvalid
	}
	now := s.editingNow()
	expires := now.Add(EditingPresenceLease)
	var path any
	if focus != "" {
		path = focus
	}
	err := s.runWrite(ctx, func(tx *sql.Tx) error {
		// MySQL reports changed rather than matched rows, so check the row first.
		var live bool
		err := tx.QueryRowContext(ctx, s.bind(`SELECT expires_at>? FROM editing_presence
			WHERE presence_id=? AND site_id=? AND content_id=? AND actor_id=? AND session_digest=? FOR UPDATE`),
			now, s.id(presence), s.id(e.SiteID), s.id(e.ContentID), s.id(e.ActorID), e.Digest[:]).Scan(&live)
		if errors.Is(err, sql.ErrNoRows) || err == nil && !live {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, s.bind("UPDATE editing_presence SET expires_at=?,focus_path=? WHERE presence_id=?"), expires, path, s.id(presence))
		return err
	})
	if err != nil {
		return time.Time{}, err
	}
	return expires, nil
}

// LeaveEditing removes a desk tab's presence and the places it held.
func (s *Store) LeaveEditing(ctx context.Context, e EditingSession, presence uuid.UUID) error {
	if !e.valid() || presence == uuid.Nil {
		return ErrInvalid
	}
	return s.runWrite(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, s.bind("DELETE FROM editing_presence WHERE presence_id=? AND site_id=? AND content_id=? AND actor_id=? AND session_digest=?"),
			s.id(presence), s.id(e.SiteID), s.id(e.ContentID), s.id(e.ActorID), e.Digest[:])
		return err
	})
}

// TakeEditingLock holds or renews a place for a desk tab for EditingLockLease. A tab holds one
// place besides the article: taking another releases the previous one. A place another live tab
// holds is refused with *EditingLockHeld unless takeOver is set; a take-over records the previous
// holder so its tab can tell its editor.
func (s *Store) TakeEditingLock(ctx context.Context, e EditingSession, presence uuid.UUID, path string, takeOver bool) (EditingLock, error) {
	if !e.valid() || presence == uuid.Nil || !ValidEditingPath(path) {
		return EditingLock{}, ErrInvalid
	}
	var lock EditingLock
	var err error
	for attempt := 0; attempt < 3; attempt++ {
		lock, err = s.takeEditingLock(ctx, e, presence, path, takeOver)
		// Two tabs can insert the same free place at once; the loser reads the winner.
		if !uniqueViolation(err) {
			break
		}
	}
	return lock, err
}

func (s *Store) takeEditingLock(ctx context.Context, e EditingSession, presence uuid.UUID, path string, takeOver bool) (EditingLock, error) {
	now := s.editingNow()
	lock := EditingLock{Path: path, PresenceID: presence, ActorID: e.ActorID, ExpiresAt: now.Add(EditingLockLease)}
	err := s.runWrite(ctx, func(tx *sql.Tx) error {
		var live bool
		err := tx.QueryRowContext(ctx, s.bind(`SELECT expires_at>? FROM editing_presence
			WHERE presence_id=? AND site_id=? AND content_id=? AND actor_id=? AND session_digest=? FOR UPDATE`),
			now, s.id(presence), s.id(e.SiteID), s.id(e.ContentID), s.id(e.ActorID), e.Digest[:]).Scan(&live)
		if errors.Is(err, sql.ErrNoRows) || err == nil && !live {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		var holder, actor uuid.UUID
		var taken uuid.NullUUID
		var expires time.Time
		err = tx.QueryRowContext(ctx, s.bind(`SELECT l.presence_id,l.actor_id,l.taken_from,l.expires_at FROM editing_locks l
			WHERE l.content_id=? AND l.lock_path=? FOR UPDATE`), s.id(e.ContentID), path).Scan(&holder, &actor, &taken, &expires)
		found := err == nil
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if found && holder != presence && expires.After(now) {
			// A hold outlives a tab that vanished without leaving; such a place is free.
			var live bool
			err = tx.QueryRowContext(ctx, s.bind("SELECT expires_at>? FROM editing_presence WHERE presence_id=?"), now, s.id(holder)).Scan(&live)
			if err != nil && !errors.Is(err, sql.ErrNoRows) {
				return err
			}
			if !live {
				expires = now
			}
		}
		if found && holder != presence && expires.After(now) {
			if !takeOver {
				held := &EditingLockHeld{Lock: EditingLock{Path: path, PresenceID: holder, ActorID: actor, TakenFrom: uuidPointer(taken), ExpiresAt: expires.UTC()}}
				if err := s.editingHolder(ctx, tx, e.SiteID, holder, &held.Holder); err != nil {
					return err
				}
				return held
			}
			lock.TakenFrom = &holder
		} else if found && holder == presence {
			lock.TakenFrom = uuidPointer(taken)
		}
		if path != EditingArticlePath {
			if _, err = tx.ExecContext(ctx, s.bind("DELETE FROM editing_locks WHERE presence_id=? AND lock_path<>? AND lock_path<>?"),
				s.id(presence), path, EditingArticlePath); err != nil {
				return err
			}
		}
		var from any
		if lock.TakenFrom != nil {
			from = s.id(*lock.TakenFrom)
		}
		if found {
			_, err = tx.ExecContext(ctx, s.bind("UPDATE editing_locks SET presence_id=?,actor_id=?,taken_from=?,expires_at=? WHERE content_id=? AND lock_path=?"),
				s.id(presence), s.id(e.ActorID), from, lock.ExpiresAt, s.id(e.ContentID), path)
			return err
		}
		_, err = tx.ExecContext(ctx, s.bind("INSERT INTO editing_locks (content_id,lock_path,site_id,presence_id,actor_id,taken_from,expires_at) VALUES (?,?,?,?,?,?,?)"),
			s.id(e.ContentID), path, s.id(e.SiteID), s.id(presence), s.id(e.ActorID), from, lock.ExpiresAt)
		return err
	})
	if err != nil {
		return EditingLock{}, err
	}
	return lock, nil
}

func (s *Store) editingHolder(ctx context.Context, tx *sql.Tx, site, presence uuid.UUID, into *EditingPresence) error {
	var focus, client sql.NullString
	var revision sql.NullInt64
	err := tx.QueryRowContext(ctx, s.bind(`SELECT p.presence_id,p.actor_id,COALESCE(u.username,''),p.actor_kind,p.client_label,p.focus_path,p.saved_revision,p.expires_at
		FROM editing_presence p JOIN site_users u ON u.site_id=p.site_id AND u.user_id=p.actor_id WHERE p.site_id=? AND p.presence_id=?`),
		s.id(site), s.id(presence)).Scan(&into.PresenceID, &into.ActorID, &into.Name, &into.Kind, &client, &focus, &revision, &into.ExpiresAt)
	into.Client, into.Focus, into.SavedRevision, into.ExpiresAt = client.String, focus.String, revision.Int64, into.ExpiresAt.UTC()
	return err
}

// ReleaseEditingLock gives up a place a desk tab holds. Releasing a place it does not hold
// changes nothing.
func (s *Store) ReleaseEditingLock(ctx context.Context, e EditingSession, presence uuid.UUID, path string) error {
	if !e.valid() || presence == uuid.Nil || !ValidEditingPath(path) {
		return ErrInvalid
	}
	return s.runWrite(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, s.bind(`DELETE FROM editing_locks WHERE content_id=? AND lock_path=? AND presence_id IN
			(SELECT presence_id FROM editing_presence WHERE presence_id=? AND site_id=? AND actor_id=? AND session_digest=?)`),
			s.id(e.ContentID), path, s.id(presence), s.id(e.SiteID), s.id(e.ActorID), e.Digest[:])
		return err
	})
}

// EditingStates reads the version, draft actor, live presence and locks of up to 100 articles
// of one site. Articles that are missing are absent from the result.
func (s *Store) EditingStates(ctx context.Context, site uuid.UUID, ids []uuid.UUID) (map[uuid.UUID]EditingState, error) {
	if site == uuid.Nil || len(ids) > maxEditingStatesPerRead {
		return nil, ErrInvalid
	}
	states := make(map[uuid.UUID]EditingState, len(ids))
	if len(ids) == 0 {
		return states, nil
	}
	now := s.editingNow()
	marks := strings.TrimSuffix(strings.Repeat("?,", len(ids)), ",")
	args := []any{s.id(site)}
	for _, id := range ids {
		args = append(args, s.id(id))
	}
	rows, err := s.db.QueryContext(ctx, s.bind(`SELECT i.content_id,i.locale,i.trashed,i.concurrency_version,i.draft_revision,r.editor_id,COALESCE(u.username,''),COALESCE(r.agent_name,'')
		FROM content_items i JOIN article_revisions r ON r.content_id=i.content_id AND r.revision=i.draft_revision
		LEFT JOIN site_users u ON u.site_id=i.site_id AND u.user_id=r.editor_id
		WHERE i.site_id=? AND i.content_id IN (`+marks+`)`), args...)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var state EditingState
		if err = rows.Scan(&state.ContentID, &state.Locale, &state.Trashed, &state.Version, &state.DraftRevision, &state.EditorID, &state.EditorName, &state.EditorAgent); err != nil {
			rows.Close()
			return nil, err
		}
		states[state.ContentID] = state
	}
	if err = errors.Join(rows.Err(), rows.Close()); err != nil {
		return nil, err
	}
	args = append(args, now)
	rows, err = s.db.QueryContext(ctx, s.bind(`SELECT p.content_id,p.presence_id,p.actor_id,COALESCE(u.username,''),p.actor_kind,p.client_label,p.focus_path,p.saved_revision,p.expires_at
		FROM editing_presence p JOIN site_users u ON u.site_id=p.site_id AND u.user_id=p.actor_id
		WHERE p.site_id=? AND p.content_id IN (`+marks+`) AND p.expires_at>?`), args...)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var content uuid.UUID
		var p EditingPresence
		var client, focus sql.NullString
		var revision sql.NullInt64
		if err = rows.Scan(&content, &p.PresenceID, &p.ActorID, &p.Name, &p.Kind, &client, &focus, &revision, &p.ExpiresAt); err != nil {
			rows.Close()
			return nil, err
		}
		p.Client, p.Focus, p.SavedRevision, p.ExpiresAt = client.String, focus.String, revision.Int64, p.ExpiresAt.UTC()
		if state, ok := states[content]; ok {
			state.Presence = append(state.Presence, p)
			states[content] = state
		}
	}
	if err = errors.Join(rows.Err(), rows.Close()); err != nil {
		return nil, err
	}
	rows, err = s.db.QueryContext(ctx, s.bind(`SELECT l.content_id,l.lock_path,l.presence_id,l.actor_id,l.taken_from,l.expires_at
		FROM editing_locks l JOIN editing_presence p ON p.presence_id=l.presence_id
		WHERE l.site_id=? AND l.content_id IN (`+marks+`) AND l.expires_at>? AND p.expires_at>?`), append(args, now)...)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var content uuid.UUID
		var l EditingLock
		var taken uuid.NullUUID
		if err = rows.Scan(&content, &l.Path, &l.PresenceID, &l.ActorID, &taken, &l.ExpiresAt); err != nil {
			rows.Close()
			return nil, err
		}
		l.TakenFrom, l.ExpiresAt = uuidPointer(taken), l.ExpiresAt.UTC()
		if state, ok := states[content]; ok {
			state.Locks = append(state.Locks, l)
			states[content] = state
		}
	}
	if err = errors.Join(rows.Err(), rows.Close()); err != nil {
		return nil, err
	}
	for id, state := range states {
		slices.SortFunc(state.Presence, func(a, b EditingPresence) int { return strings.Compare(a.PresenceID.String(), b.PresenceID.String()) })
		slices.SortFunc(state.Locks, func(a, b EditingLock) int { return strings.Compare(a.Path, b.Path) })
		states[id] = state
	}
	return states, nil
}

// EditingSettings reads the site's editing policy.
func (s *Store) EditingSettings(ctx context.Context, site uuid.UUID) (EditingSettings, error) {
	return s.editingSettings(ctx, s.db, site)
}

func (s *Store) editingSettings(ctx context.Context, q rowQueryer, site uuid.UUID) (EditingSettings, error) {
	if site == uuid.Nil {
		return EditingSettings{}, ErrInvalid
	}
	var settings EditingSettings
	err := q.QueryRowContext(ctx, s.bind("SELECT version,exclusive_editing FROM editing_settings WHERE site_id=?"), s.id(site)).Scan(&settings.Version, &settings.Exclusive)
	if errors.Is(err, sql.ErrNoRows) {
		return EditingSettings{}, nil
	}
	return settings, err
}

// SetEditingSettings saves the site's editing policy if its version is still expected; a stale
// version returns ErrConflict with the current settings.
func (s *Store) SetEditingSettings(ctx context.Context, site uuid.UUID, expected int64, exclusive bool) (EditingSettings, error) {
	if site == uuid.Nil || expected < 0 {
		return EditingSettings{}, ErrInvalid
	}
	var saved EditingSettings
	err := s.runWrite(ctx, func(tx *sql.Tx) error {
		var current EditingSettings
		err := tx.QueryRowContext(ctx, s.bind("SELECT version,exclusive_editing FROM editing_settings WHERE site_id=? FOR UPDATE"), s.id(site)).Scan(&current.Version, &current.Exclusive)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if current.Version != expected {
			saved = current
			return ErrConflict
		}
		saved = EditingSettings{Version: expected + 1, Exclusive: exclusive}
		if expected == 0 {
			_, err = tx.ExecContext(ctx, s.bind("INSERT INTO editing_settings (site_id,exclusive_editing,version) VALUES (?,?,?)"), s.id(site), exclusive, saved.Version)
			if uniqueViolation(err) {
				return ErrConflict
			}
			return err
		}
		_, err = tx.ExecContext(ctx, s.bind("UPDATE editing_settings SET exclusive_editing=?,version=? WHERE site_id=? AND version=?"), exclusive, saved.Version, s.id(site), expected)
		return err
	})
	return saved, err
}

// checkExclusiveEditing refuses a draft write by an account other than the one holding the live
// article lock while the site enforces exclusive editing. The caller holds the item lock.
func (s *Store) checkExclusiveEditing(ctx context.Context, tx *sql.Tx, site, content, editor uuid.UUID) error {
	if !s.ModuleOn(ctx, builtinmodules.Collaboration) {
		return nil
	}
	var holder uuid.UUID
	err := tx.QueryRowContext(ctx, s.bind(`SELECT l.actor_id FROM editing_settings e
		JOIN editing_locks l ON l.site_id=e.site_id AND l.content_id=? AND l.lock_path=?
		JOIN editing_presence p ON p.presence_id=l.presence_id
		WHERE e.site_id=? AND e.exclusive_editing=TRUE AND l.expires_at>? AND p.expires_at>?`),
		s.id(content), EditingArticlePath, s.id(site), s.editingNow(), s.editingNow()).Scan(&holder)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if holder != editor {
		return ErrEditingLocked
	}
	return nil
}

// recordEditingSave lists an integration key or agent that saved a draft revision, so editors
// see it in presence and as the actor of the revision.
func (s *Store) recordEditingSave(ctx context.Context, tx *sql.Tx, site, content, actor uuid.UUID, kind string, credential uuid.UUID, client string, revision int64) error {
	if credential == uuid.Nil || kind != EditingKey && kind != EditingAgent {
		return ErrInvalid
	}
	if !s.ModuleOn(ctx, builtinmodules.Collaboration) {
		return nil
	}
	if len(client) > 128 {
		client = client[:128]
		for !utf8ValidPrefix(client) {
			client = client[:len(client)-1]
		}
	}
	id, err := s.newID()
	if err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, s.bind("DELETE FROM editing_presence WHERE content_id=? AND credential_id=?"), s.id(content), s.id(credential)); err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, s.bind(`INSERT INTO editing_presence (presence_id,site_id,content_id,actor_id,actor_kind,credential_id,client_label,saved_revision,expires_at)
		VALUES (?,?,?,?,?,?,?,?,?)`), s.id(id), s.id(site), s.id(content), s.id(actor), kind, s.id(credential), client, revision, s.editingNow().Add(EditingSaveLease))
	return err
}

func utf8ValidPrefix(text string) bool {
	return strings.ToValidUTF8(text, "�") == text
}
