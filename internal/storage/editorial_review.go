package storage

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
)

var ErrNoReviewer = errors.New("no eligible independent reviewer")
var ErrReviewForbidden = errors.New("editorial review is forbidden")
var ErrReviewRequired = errors.New("this revision requires editorial review approval")
var ErrReviewStale = errors.New("editorial review version changed")

const MaxEditorialReviewNoteBytes = 4000

type EditorialReview struct {
	ID                uuid.UUID  `json:"id"`
	SiteID            uuid.UUID  `json:"site_id"`
	ContentID         uuid.UUID  `json:"content_id"`
	Revision          int64      `json:"revision"`
	CurrentRevision   int64      `json:"current_revision"`
	Locale            string     `json:"locale"`
	Title             string     `json:"title"`
	RequesterID       uuid.UUID  `json:"requester_id"`
	RequesterUsername string     `json:"requester_username,omitempty"`
	ReviewerID        *uuid.UUID `json:"reviewer_id,omitempty"`
	ReviewerUsername  string     `json:"reviewer_username,omitempty"`
	State             string     `json:"state"`
	Version           int64      `json:"version"`
	RequestNote       string     `json:"request_note"`
	DecisionNote      string     `json:"decision_note,omitempty"`
	DecidedByUsername string     `json:"decided_by_username,omitempty"`
	DecidedBy         *uuid.UUID `json:"decided_by,omitempty"`
	RequestedAt       time.Time  `json:"requested_at"`
	DecidedAt         *time.Time `json:"decided_at,omitempty"`
	CanDecide         bool       `json:"can_decide"`
	CanComment        bool       `json:"can_comment"`
	gardenID          uuid.UUID
	typeID            uuid.UUID
	ownerID           uuid.UUID
	trashed           bool
}

func (r EditorialReview) target() Target {
	return TargetFor(r.gardenID, r.Locale, r.typeID, r.ownerID)
}

type EditorialReviewRequest struct {
	SiteID, ContentID, ActorID, ReviewerID uuid.UUID
	Revision, ExpectedVersion              int64
	Note                                   string
}

type EditorialReviewDecision struct {
	SiteID, ContentID, ActorID uuid.UUID
	Revision, ExpectedVersion  int64
	Decision, Note             string
}

type EditorialReviewQuery struct {
	SiteID, ActorID, ContentID, After uuid.UUID
	Locale                            string
	Limit                             int
	PendingOnly, AssignedToMe         bool
}

type EditorialReviewer struct {
	ID       uuid.UUID `json:"id"`
	Username string    `json:"username"`
}

func validEditorialReviewNote(note string) bool {
	return len(note) <= MaxEditorialReviewNoteBytes && utf8.ValidString(note) &&
		strings.IndexFunc(note, func(r rune) bool {
			return unicode.IsControl(r) && r != '\n' && r != '\r' && r != '\t'
		}) < 0
}

func (s *Store) editorialReviewGrant(ctx context.Context, tx *sql.Tx, site, actor uuid.UUID) (UserGrant, error) {
	grant, err := s.lockSiteUserGrant(ctx, tx, site, actor)
	if errors.Is(err, ErrNotFound) {
		return UserGrant{}, ErrReviewForbidden
	}
	return grant, err
}

func (s *Store) editorialReviewOwner(ctx context.Context, tx *sql.Tx, site, id uuid.UUID) (uuid.UUID, error) {
	var owner uuid.UUID
	err := tx.QueryRowContext(ctx, s.bind("SELECT owner_id FROM content_items WHERE site_id=? AND content_id=?"),
		s.id(site), s.id(id)).Scan(&owner)
	if errors.Is(err, sql.ErrNoRows) {
		return uuid.Nil, ErrNotFound
	}
	return owner, err
}

// SubmitEditorialReview pins the current immutable draft without changing its
// editorial version. The shared item lock orders submission with publication.
func (s *Store) SubmitEditorialReview(ctx context.Context, in EditorialReviewRequest) (EditorialReview, error) {
	if in.SiteID == uuid.Nil || in.ContentID == uuid.Nil || in.ActorID == uuid.Nil ||
		in.Revision < 1 || in.ExpectedVersion < 1 || !validEditorialReviewNote(in.Note) {
		return EditorialReview{}, ErrInvalid
	}
	var result EditorialReview
	err := s.runWrite(ctx, func(tx *sql.Tx) error {
		return s.submitEditorialReviewTx(ctx, tx, in, false, &result)
	})
	if err != nil {
		return EditorialReview{}, err
	}
	return result, nil
}

func (s *Store) submitEditorialReviewTx(ctx context.Context, tx *sql.Tx, in EditorialReviewRequest, reassign bool, result *EditorialReview) error {
	grant, err := s.editorialReviewGrant(ctx, tx, in.SiteID, in.ActorID)
	if err != nil {
		return err
	}
	var reviewer UserGrant
	if in.ReviewerID != uuid.Nil {
		reviewer, err = s.editorialReviewGrant(ctx, tx, in.SiteID, in.ReviewerID)
		if err != nil {
			return err
		}
	}
	change := PublicationChange{SiteID: in.SiteID, ContentID: in.ContentID, ActorID: in.ActorID}
	t, err := s.lockPublicationVersion(ctx, tx, change, true)
	if err != nil {
		return err
	}
	target := t.target()
	if !grant.Access().Item(CapContent, target) || !grant.Access().Item(CapReadDraft, target) {
		return ErrReviewForbidden
	}
	if t.trashed || (!reassign && t.ExpectedVersion != in.ExpectedVersion) || t.draftRevision != in.Revision {
		return ErrConflict
	}
	if reassign {
		prior, err := s.editorialReview(ctx, tx, in.SiteID, in.ContentID, in.Revision)
		if err != nil {
			return err
		}
		if prior.RequesterID != in.ActorID {
			return ErrReviewForbidden
		}
		if prior.Version != in.ExpectedVersion {
			return ErrReviewStale
		}
		if prior.State != "pending" || (prior.ReviewerID == nil && in.ReviewerID == uuid.Nil) || (prior.ReviewerID != nil && *prior.ReviewerID == in.ReviewerID) {
			return ErrConflict
		}
	}
	if in.ReviewerID == uuid.Nil {
		var candidates []EditorialReviewer
		if err := s.editorialReviewersTx(ctx, tx, in.SiteID, in.ActorID, in.ContentID, uuid.Nil, 1, &candidates); err != nil {
			return err
		}
		if len(candidates) == 0 {
			return ErrNoReviewer
		}
	} else {
		if !eligibleEditorialReviewer(in.ReviewerID, in.ActorID, t.ownerID, reviewer.Access(), target) {
			return ErrReviewForbidden
		}
	}
	if reassign {
		_, err = tx.ExecContext(ctx, s.bind("UPDATE editorial_reviews SET reviewer_id=?,version=version+1 WHERE site_id=? AND content_id=? AND revision=?"),
			s.nullableID(in.ReviewerID), s.id(in.SiteID), s.id(in.ContentID), in.Revision)
		if err != nil {
			return err
		}
	} else {
		id, err := uuid.NewV7()
		if err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, s.bind("INSERT INTO editorial_reviews "+
			"(review_id,site_id,content_id,revision,requester_id,reviewer_id,state,version,request_note,decision_note,requested_at) "+
			"VALUES (?,?,?,?,?,?,'pending',1,?,'',?)"),
			s.id(id), s.id(in.SiteID), s.id(in.ContentID), in.Revision, s.id(in.ActorID), s.nullableID(in.ReviewerID),
			in.Note, s.now().UTC().Truncate(time.Microsecond)); err != nil {
			if uniqueViolation(err) {
				return ErrConflict
			}
			return err
		}
	}
	*result, err = s.editorialReview(ctx, tx, in.SiteID, in.ContentID, in.Revision)
	result.CanComment = err == nil
	if err != nil {
		return err
	}
	return s.notifyReviewRequestedTx(ctx, tx, *result, in.ReviewerID)
}

func eligibleEditorialReviewer(actor, requester, owner uuid.UUID, acc Access, target Target) bool {
	return actor != requester && actor != owner &&
		acc.Item(CapReadDraft, target) && acc.Item(CapReview, target)
}

func (r EditorialReview) canDecide(actor uuid.UUID, acc Access) bool {
	return !r.trashed && r.State == "pending" && r.Revision == r.CurrentRevision && r.canReview(actor, acc)
}

func (r EditorialReview) canReview(actor uuid.UUID, acc Access) bool {
	return (r.ReviewerID == nil || *r.ReviewerID == actor) &&
		eligibleEditorialReviewer(actor, r.RequesterID, r.ownerID, acc, r.target())
}

// setAbilities tells what the reader may do with the review.
func (r *EditorialReview) setAbilities(actor uuid.UUID, acc Access) {
	r.CanDecide, r.CanComment = r.canDecide(actor, acc), r.canComment(acc)
}

// canComment requires both draft read access and the comment capability. A
// comment changes neither the article nor the decision.
func (r EditorialReview) canComment(acc Access) bool {
	return !r.trashed && acc.Item(CapReadDraft, r.target()) && acc.Item(CapComment, r.target())
}

// DecideEditorialReview changes a pending request once. A later draft has a
// separate revision and does not inherit its predecessor's decision.
func (s *Store) DecideEditorialReview(ctx context.Context, in EditorialReviewDecision) (EditorialReview, error) {
	if in.SiteID == uuid.Nil || in.ContentID == uuid.Nil || in.ActorID == uuid.Nil || in.Revision < 1 ||
		in.ExpectedVersion < 1 || !validEditorialReviewNote(in.Note) ||
		(in.Decision == "changes_requested" && strings.TrimSpace(in.Note) == "") ||
		(in.Decision != "approved" && in.Decision != "changes_requested") {
		return EditorialReview{}, ErrInvalid
	}
	var result EditorialReview
	err := s.runWrite(ctx, func(tx *sql.Tx) error {
		return s.decideEditorialReviewTx(ctx, tx, in, &result)
	})
	if err != nil && !errors.Is(err, ErrReviewStale) {
		return EditorialReview{}, err
	}
	return result, err
}

func (s *Store) decideEditorialReviewTx(ctx context.Context, tx *sql.Tx, in EditorialReviewDecision, result *EditorialReview) error {
	grant, err := s.editorialReviewGrant(ctx, tx, in.SiteID, in.ActorID)
	if err != nil {
		return err
	}
	t, err := s.lockPublicationVersion(ctx, tx, PublicationChange{SiteID: in.SiteID, ContentID: in.ContentID, ActorID: in.ActorID}, true)
	if err != nil {
		return err
	}
	acc := grant.Access()
	target := t.target()
	if !acc.Item(CapReadDraft, target) || !acc.Item(CapReview, target) {
		return ErrReviewForbidden
	}
	if t.trashed {
		return ErrConflict
	}
	prior, err := s.editorialReview(ctx, tx, in.SiteID, in.ContentID, in.Revision)
	if err != nil {
		return err
	}
	if !prior.canReview(in.ActorID, acc) {
		return ErrReviewForbidden
	}
	prior.CanComment = prior.canComment(acc)
	if prior.Version != in.ExpectedVersion {
		prior.CanDecide = prior.canDecide(in.ActorID, acc)
		*result = prior
		return ErrReviewStale
	}
	if !prior.canDecide(in.ActorID, acc) {
		return ErrConflict
	}
	when := s.now().UTC().Truncate(time.Microsecond)
	if _, err = tx.ExecContext(ctx, s.bind("UPDATE editorial_reviews SET state=?,version=version+1,decision_note=?,decided_by=?,decided_at=? WHERE review_id=?"),
		in.Decision, in.Note, s.id(in.ActorID), when, s.id(prior.ID)); err != nil {
		return err
	}
	*result, err = s.editorialReview(ctx, tx, in.SiteID, in.ContentID, in.Revision)
	if err != nil {
		return err
	}
	result.CanComment = result.canComment(acc)
	return s.notifyReviewDecidedTx(ctx, tx, *result)
}

const editorialReviewColumns = `SELECT r.review_id,r.site_id,r.content_id,r.revision,c.draft_revision,c.garden_id,c.type_id,c.locale,a.title,c.owner_id,c.trashed,
	r.requester_id,COALESCE(requester.username,'Erased account'),r.reviewer_id,reviewer.username,r.state,r.version,r.request_note,r.decision_note,r.decided_by,decider.username,r.requested_at,r.decided_at`

const editorialReviewArticle = ` JOIN content_items c ON c.site_id=r.site_id AND c.content_id=r.content_id
	JOIN content_types t ON t.site_id=c.site_id AND t.type_id=c.type_id AND t.provisioning_state='active'
	JOIN article_revisions a ON a.content_id=r.content_id AND a.revision=r.revision
	JOIN site_users requester ON requester.site_id=r.site_id AND requester.user_id=r.requester_id
	LEFT JOIN site_users reviewer ON reviewer.site_id=r.site_id AND reviewer.user_id=r.reviewer_id
 LEFT JOIN site_users decider ON decider.site_id=r.site_id AND decider.user_id=r.decided_by`

func (s *Store) editorialReview(ctx context.Context, tx *sql.Tx, site, id uuid.UUID, revision int64) (EditorialReview, error) {
	return scanEditorialReview(tx.QueryRowContext(ctx, s.bind(editorialReviewColumns+" FROM editorial_reviews r"+editorialReviewArticle+
		" WHERE r.site_id=? AND r.content_id=? AND r.revision=?"), s.id(site), s.id(id), revision))
}

type editorialReviewScanner interface{ Scan(...any) error }

func scanEditorialReview(row editorialReviewScanner) (EditorialReview, error) {
	var result EditorialReview
	var reviewer, decidedBy uuid.NullUUID
	var reviewerUsername, deciderUsername sql.NullString
	var decidedAt sql.NullTime
	err := row.Scan(&result.ID, &result.SiteID, &result.ContentID, &result.Revision, &result.CurrentRevision, &result.gardenID, &result.typeID, &result.Locale, &result.Title, &result.ownerID, &result.trashed,
		&result.RequesterID, &result.RequesterUsername, &reviewer, &reviewerUsername, &result.State, &result.Version, &result.RequestNote, &result.DecisionNote,
		&decidedBy, &deciderUsername, &result.RequestedAt, &decidedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return EditorialReview{}, ErrNotFound
	}
	if err != nil {
		return EditorialReview{}, err
	}
	if reviewer.Valid {
		result.ReviewerID = &reviewer.UUID
		result.ReviewerUsername = reviewerUsername.String
		if !reviewerUsername.Valid {
			result.ReviewerUsername = "Erased account"
		}
	}
	if decidedBy.Valid {
		result.DecidedBy = &decidedBy.UUID
		result.DecidedByUsername = deciderUsername.String
		if !deciderUsername.Valid {
			result.DecidedByUsername = "Erased account"
		}
	}
	if decidedAt.Valid {
		result.DecidedAt = &decidedAt.Time
	}
	return result, nil
}

// EditorialReviews applies the durable actor scope before selecting a page.
func (s *Store) EditorialReviews(ctx context.Context, in EditorialReviewQuery) ([]EditorialReview, error) {
	if in.SiteID == uuid.Nil || in.ActorID == uuid.Nil || in.Limit < 1 || in.Limit > 101 {
		return nil, ErrInvalid
	}
	if in.Locale != "" {
		locale, err := normalizeLocale(in.Locale)
		if err != nil {
			return nil, err
		}
		in.Locale = locale
	}
	var result []EditorialReview
	err := s.runWrite(ctx, func(tx *sql.Tx) error {
		return s.editorialReviewsTx(ctx, tx, in, &result)
	})
	if err != nil {
		return nil, err
	}
	return result, nil
}

func (s *Store) editorialReviewsTx(ctx context.Context, tx *sql.Tx, in EditorialReviewQuery, result *[]EditorialReview) error {
	grant, err := s.editorialReviewGrant(ctx, tx, in.SiteID, in.ActorID)
	if err != nil {
		return err
	}
	acc := grant.Access()
	reach := acc.Reach(CapReadDraft)
	if reach.Empty() || (in.Locale != "" && !reach.covers(in.Locale)) {
		return ErrReviewForbidden
	}
	query, args := s.editorialReviewScopedPage(in, reach.Narrow(in.Locale), in.ContentID)
	rows, err := tx.QueryContext(ctx, s.bind(query), args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	*result = make([]EditorialReview, 0, in.Limit)
	for rows.Next() {
		review, err := scanEditorialReview(rows)
		if err != nil {
			return err
		}
		review.CanDecide = review.canDecide(in.ActorID, acc)
		review.CanComment = review.canComment(acc)
		*result = append(*result, review)
	}
	return rows.Err()
}

func (s *Store) editorialReviewPage(in EditorialReviewQuery, locale string, id uuid.UUID) (string, []any) {
	reach := EverythingReach()
	if locale != "" {
		reach = LocaleReach(locale)
	}
	return s.editorialReviewScopedPage(in, reach, id)
}

func (s *Store) editorialReviewScopedPage(in EditorialReviewQuery, reach Reach, id uuid.UUID) (string, []any) {
	page := `SELECT r.review_id FROM editorial_reviews r
		JOIN content_items c ON c.site_id=r.site_id AND c.content_id=r.content_id
		JOIN content_types t ON t.site_id=c.site_id AND t.type_id=c.type_id AND t.provisioning_state='active'
		WHERE r.site_id=? AND c.trashed=FALSE`
	args := []any{s.id(in.SiteID)}
	if clause, reachArgs := s.reachWhere(reach, "c"); clause != "" {
		page += " AND " + clause
		args = append(args, reachArgs...)
	}
	if id != uuid.Nil {
		page += " AND r.content_id=?"
		args = append(args, s.id(id))
	}
	// The desk needs the current article review on its first page. Use the
	// immutable revision for history ordering, even on nodes with clock skew.
	// The site-wide work queue keeps its original stable ID cursor.
	order := "r.review_id"
	if in.ContentID != uuid.Nil {
		order = "r.revision DESC"
	}
	if in.After != uuid.Nil {
		if in.ContentID != uuid.Nil {
			page += " AND r.revision<(SELECT prior.revision FROM editorial_reviews prior WHERE prior.site_id=? AND prior.content_id=? AND prior.review_id=?)"
			args = append(args, s.id(in.SiteID), s.id(in.ContentID), s.id(in.After))
		} else {
			page += " AND r.review_id>?"
			args = append(args, s.id(in.After))
		}
	}
	if in.PendingOnly {
		page += " AND r.state='pending' AND r.revision=c.draft_revision"
	}
	if in.AssignedToMe {
		page += " AND r.reviewer_id=?"
		args = append(args, s.id(in.ActorID))
	}
	query := editorialReviewColumns + " FROM (" + page + " ORDER BY " + order + " LIMIT ?) found" +
		" JOIN editorial_reviews r ON r.review_id=found.review_id" + editorialReviewArticle + " ORDER BY " + order
	return query, append(args, in.Limit)
}

// EditorialReviewers returns only currently eligible publishers for the
// specified content item, including scoped custom roles.
func (s *Store) EditorialReviewers(ctx context.Context, site, actor, id, after uuid.UUID, limit int) ([]EditorialReviewer, error) {
	if site == uuid.Nil || actor == uuid.Nil || id == uuid.Nil || limit < 1 || limit > 101 {
		return nil, ErrInvalid
	}
	var result []EditorialReviewer
	err := s.runWrite(ctx, func(tx *sql.Tx) error {
		return s.editorialReviewersTx(ctx, tx, site, actor, id, after, limit, &result)
	})
	if err != nil {
		return nil, err
	}
	return result, nil
}

func (s *Store) editorialReviewersTx(ctx context.Context, tx *sql.Tx, site, actor, id, after uuid.UUID, limit int, result *[]EditorialReviewer) error {
	grant, err := s.editorialReviewGrant(ctx, tx, site, actor)
	if err != nil {
		return err
	}
	var gardenID, typeID, owner uuid.UUID
	var locale string
	err = tx.QueryRowContext(ctx, s.bind(`SELECT c.garden_id,c.locale,c.type_id,c.owner_id FROM content_items c
		JOIN content_types t ON t.site_id=c.site_id AND t.type_id=c.type_id AND t.provisioning_state='active'
		WHERE c.site_id=? AND c.content_id=? AND c.trashed=FALSE`), s.id(site), s.id(id)).Scan(&gardenID, &locale, &typeID, &owner)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	acc := grant.Access()
	target := TargetFor(gardenID, locale, typeID, owner)
	if !acc.Item(CapReadDraft, target) || !acc.Item(CapContent, target) {
		return ErrReviewForbidden
	}
	holds, holdArgs := s.userHasArticleGrantLitSQL("u", gardenID, locale, typeID, owner, capReview, false, s.now().UTC())
	query := `SELECT u.user_id,u.username FROM site_users u
		WHERE u.site_id=? AND u.user_id<>? AND u.user_id<>? AND u.username IS NOT NULL AND u.erased_at IS NULL
		  AND ` + holds
	args := append([]any{s.id(site), s.id(actor), s.id(owner)}, holdArgs...)
	if after != uuid.Nil {
		query += " AND u.user_id>?"
		args = append(args, s.id(after))
	}
	rows, err := tx.QueryContext(ctx, s.bind(query+" ORDER BY u.user_id LIMIT ?"), append(args, limit)...)
	if err != nil {
		return err
	}
	defer rows.Close()
	*result = make([]EditorialReviewer, 0, limit)
	for rows.Next() {
		var reviewer EditorialReviewer
		if err = rows.Scan(&reviewer.ID, &reviewer.Username); err != nil {
			return err
		}
		*result = append(*result, reviewer)
	}
	return rows.Err()
}

// The caller holds the item lock shared by review writes and publication.
// Correlating against its pinned revision avoids a second read round trip.
const editorialReviewBlocked = `(EXISTS (
	SELECT 1 FROM editorial_reviews WHERE site_id=? AND content_id=a.content_id
) AND NOT EXISTS (
	SELECT 1 FROM editorial_reviews WHERE site_id=? AND content_id=a.content_id
		AND revision=a.revision AND state='approved'
))`
