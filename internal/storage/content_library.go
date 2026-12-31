package storage

import (
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
)

// The desk's numbered article list. It sorts, filters and counts in SQL within
// the caller's editorial scope, so a page and its total never include items
// the grant hides. Ordering by a computed date or a title reads every matching
// row before the page; the keyset EditorialList remains for pickers and scale paths.

// Library statuses, as the desk names its views.
const (
	LibraryAll       = ""
	LibraryMine      = "mine"
	LibraryPublished = "published"
	LibraryDrafts    = "drafts"
	LibraryScheduled = "scheduled"
	LibraryPrivate   = "private"
	LibraryTrash     = "trash"
)

// Library orders.
const (
	LibraryByDate   = "date"
	LibraryByTitle  = "title"
	LibraryByAuthor = "author"
)

// MaxLibraryPageSize bounds one numbered page.
const MaxLibraryPageSize = 100

// MaxLibraryOffset bounds how deep a numbered page may start.
const MaxLibraryOffset = 1_000_000

// ContentLibraryQuery selects one numbered page of the desk's article list.
type ContentLibraryQuery struct {
	Scope EditorialScope
	// Status is one of the Library* statuses.
	Status string
	// ActorID is the reader, for the "mine" status.
	ActorID uuid.UUID
	// OwnerID and TermID filter by author and by category.
	OwnerID, TermID uuid.UUID
	// WithoutFieldID keeps the articles whose draft has no value for a field.
	WithoutFieldID uuid.UUID
	// Month filters by the list date, "YYYY-MM" in the site's time zone
	// (General settings).
	Month string
	// Search matches the current draft like SearchEditorial; not for Trash.
	Search string
	// OrderBy is one of the LibraryBy* orders; Descending reverses it.
	OrderBy    string
	Descending bool
	Offset     int
	Limit      int
}

// LibraryTerm is a category assigned to the current draft, labelled in the item's locale.
type LibraryTerm struct {
	TermID uuid.UUID `json:"term_id"`
	Label  string    `json:"label"`
}

// LibraryTranslation is another locale of the same article and its state.
type LibraryTranslation struct {
	ContentID uuid.UUID `json:"content_id"`
	Locale    string    `json:"locale"`
	Title     string    `json:"title"`
	// State is published, private, scheduled or draft.
	State string `json:"state"`
}

// ContentLibraryItem is one row of the desk's article list.
type ContentLibraryItem struct {
	EditorialItem
	Slug    string    `json:"slug"`
	OwnerID uuid.UUID `json:"owner_id"`
	// Author is the owner's username; empty when the account no longer exists.
	Author string `json:"author"`
	// ModifiedAt is when the current draft revision was saved.
	ModifiedAt  time.Time  `json:"modified_at"`
	PublishedAt *time.Time `json:"published_at,omitempty"`
	// ScheduledAt and ScheduleAction describe a pending schedule.
	ScheduledAt        *time.Time           `json:"scheduled_at,omitempty"`
	ScheduleGeneration int64                `json:"schedule_generation,omitempty"`
	ScheduleAction     string               `json:"schedule_action,omitempty"`
	Categories         []LibraryTerm        `json:"categories"`
	Translations       []LibraryTranslation `json:"translations"`
	TranslationGroupID uuid.UUID            `json:"translation_group_id,omitzero"`

	translationGroup uuid.UUID
}

// ContentLibraryPage is one numbered page and the number of matching items.
type ContentLibraryPage struct {
	Items []ContentLibraryItem `json:"items"`
	Total int64                `json:"total"`
}

// ContentLibraryCounts are the item counts of the desk's status views.
type ContentLibraryCounts struct {
	All       int64  `json:"all"`
	Mine      int64  `json:"mine"`
	Published int64  `json:"published"`
	Drafts    int64  `json:"drafts"`
	Scheduled int64  `json:"scheduled"`
	Private   int64  `json:"private"`
	Trash     *int64 `json:"trash,omitempty"`
}

// LibraryAuthor is an account that owns at least one active item in scope.
type LibraryAuthor struct {
	UserID   uuid.UUID `json:"user_id"`
	Username string    `json:"username"`
}

// LibraryCategory is a category assigned to an active draft in scope, with
// its label in each locale that has one.
type LibraryCategory struct {
	TermID uuid.UUID         `json:"term_id"`
	Labels map[string]string `json:"labels"`
}

// ContentLibraryFilters holds the counts and filter choices of the desk's list.
type ContentLibraryFilters struct {
	Counts     ContentLibraryCounts `json:"counts"`
	Authors    []LibraryAuthor      `json:"authors"`
	Months     []string             `json:"months"`
	Locales    []string             `json:"locales"`
	Categories []LibraryCategory    `json:"categories"`
	Next       string               `json:"next,omitempty"`
}

const (
	maxLibraryAuthors    = 200
	maxLibraryMonths     = 240
	maxLibraryCategories = 500
)

// Resume each non-exhausted list at its last complete choice. These sort
// keys never replace any scope predicate, even for a caller-supplied cursor.
type libraryFilterCursor struct {
	Author   *LibraryAuthor `json:"author,omitempty"`
	Category uuid.UUID      `json:"category,omitzero"`
	Month    string         `json:"month,omitempty"`
}

func (c libraryFilterCursor) encode() (string, error) {
	if c == (libraryFilterCursor{}) {
		return "", nil
	}
	data, err := json.Marshal(c)
	return base64.RawURLEncoding.EncodeToString(data), err
}

func parseLibraryFilterCursor(after string) (libraryFilterCursor, error) {
	var c libraryFilterCursor
	if after == "" {
		return c, nil
	}
	if len(after) > 2048 {
		return c, ErrInvalid
	}
	data, err := base64.RawURLEncoding.DecodeString(after)
	if err != nil || json.Unmarshal(data, &c) != nil || c == (libraryFilterCursor{}) ||
		(c.Author != nil && (c.Author.UserID == uuid.Nil || strings.ContainsRune(c.Author.Username, 0))) {
		return c, ErrInvalid
	}
	if c.Month != "" {
		_, _, err = LibraryMonthRange(c.Month)
	}
	return c, err
}

// The list date: the publication instant, the due instant of a pending
// schedule for an unpublished item, otherwise when the draft was saved.
const libraryDateSQL = `CASE WHEN p.content_id IS NOT NULL THEN p.published_at WHEN sc.content_id IS NOT NULL THEN sc.due_at ELSE a.created_at END`

const libraryFromSQL = ` FROM content_items i
	JOIN content_types t ON t.type_id=i.type_id AND t.site_id=i.site_id AND t.provisioning_state='active'
	JOIN article_revisions a ON a.content_id=i.content_id AND a.revision=i.draft_revision
	LEFT JOIN published_items p ON p.site_id=i.site_id AND p.content_id=i.content_id
	LEFT JOIN publication_schedules sc ON sc.site_id=i.site_id AND sc.content_id=i.content_id AND sc.state='pending'`

// ValidLibraryStatus reports whether status names a desk view.
func ValidLibraryStatus(status string) bool {
	return slices.Contains([]string{LibraryAll, LibraryMine, LibraryPublished, LibraryDrafts, LibraryScheduled, LibraryPrivate, LibraryTrash}, status)
}

// LibraryMonthRange returns the UTC bounds of a "YYYY-MM" month.
func LibraryMonthRange(month string) (time.Time, time.Time, error) {
	return libraryMonthBounds(month, time.UTC)
}

// libraryMonthBounds returns the instants a civil month of location starts and ends at.
func libraryMonthBounds(month string, location *time.Location) (time.Time, time.Time, error) {
	start, err := time.ParseInLocation("2006-01", month, location)
	if err != nil || len(month) != 7 || start.Year() < 1 || start.Year() > 9998 {
		return time.Time{}, time.Time{}, ErrInvalid
	}
	return start.UTC(), start.AddDate(0, 1, 0).UTC(), nil
}

// siteLocation is the time zone of the site's General settings.
func (s *Store) siteLocation(ctx context.Context, site uuid.UUID) (*time.Location, error) {
	settings, err := s.SiteGeneral(ctx, site)
	if err != nil {
		return nil, err
	}
	return settings.Dates().Location(), nil
}

// libraryScope appends the site, lifecycle and grant restrictions shared by
// every list query.
func (s *Store) libraryScope(scope EditorialScope, trashed bool) (string, []any) {
	where := " WHERE i.site_id=? AND i.trashed=?"
	args := []any{s.id(scope.SiteID), trashed}
	if scope.GardenID != uuid.Nil {
		where += " AND i.garden_id=?"
		args = append(args, s.id(scope.GardenID))
	}
	if scope.TypeID != uuid.Nil {
		where += " AND i.type_id=?"
		args = append(args, s.id(scope.TypeID))
	}
	if scope.TypeKey != "" {
		where += " AND t.api_key=?"
		args = append(args, scope.TypeKey)
	}
	if clause, tkArgs := typeKeysClause("t", scope.TypeKeys); clause != "" {
		where += " AND " + clause
		args = append(args, tkArgs...)
	}
	if clause, reachArgs := s.reachWhere(scope.effectiveReach(), "i"); clause != "" {
		where += " AND " + clause
		args = append(args, reachArgs...)
	}
	if scope.ContentID != uuid.Nil {
		where += " AND i.content_id=?"
		args = append(args, s.id(scope.ContentID))
	}
	return where, args
}

func (s *Store) libraryWhere(q ContentLibraryQuery, words []string, location *time.Location) (string, []any, error) {
	where, args := s.libraryScope(q.Scope, q.Status == LibraryTrash)
	switch q.Status {
	case LibraryMine:
		where += " AND i.owner_id=?"
		args = append(args, s.id(q.ActorID))
	case LibraryPublished:
		where += " AND p.visibility='public'"
	case LibraryPrivate:
		where += " AND p.visibility='private'"
	case LibraryDrafts:
		where += " AND p.content_id IS NULL AND sc.content_id IS NULL"
	case LibraryScheduled:
		where += " AND sc.content_id IS NOT NULL"
	}
	if q.OwnerID != uuid.Nil {
		where += " AND i.owner_id=?"
		args = append(args, s.id(q.OwnerID))
	}
	if q.TermID != uuid.Nil {
		where += " AND EXISTS (SELECT 1 FROM term_assignments ta WHERE ta.content_id=i.content_id AND ta.revision=i.draft_revision AND ta.term_id=?)"
		args = append(args, s.id(q.TermID))
	}
	if q.WithoutFieldID != uuid.Nil {
		// The document names each value's field, and no other identifier equals it.
		where += " AND " + s.jsonText("a.fields") + " NOT LIKE ?"
		args = append(args, "%"+q.WithoutFieldID.String()+"%")
	}
	if q.Month != "" {
		from, until, err := libraryMonthBounds(q.Month, location)
		if err != nil {
			return "", nil, err
		}
		where += " AND " + libraryDateSQL + ">=? AND " + libraryDateSQL + "<?"
		args = append(args, from, until)
	}
	if len(words) > 0 {
		// The same current-draft document and postings as SearchEditorial.
		where += ` AND EXISTS (SELECT 1 FROM content_search_documents d WHERE d.content_id=i.content_id
			AND d.scope='draft' AND d.revision=i.draft_revision AND d.publication_generation=0)`
		predicates, terms := searchWordPredicates("i.content_id", searchDraftScope, words)
		where += predicates
		args = append(args, terms...)
	}
	return where, args, nil
}

func libraryOrder(orderBy string, descending bool, search string) (string, []any, error) {
	direction := " ASC"
	if descending {
		direction = " DESC"
	}
	switch orderBy {
	case LibraryByDate, "":
		if search != "" {
			rank, rankArgs := titleMatchRankSQL("a.title", search)
			return " ORDER BY " + rank + "," + libraryDateSQL + direction + ",i.content_id" + direction, rankArgs, nil
		}
		return " ORDER BY " + libraryDateSQL + direction + ",i.content_id" + direction, nil, nil
	case LibraryByTitle:
		return " ORDER BY LOWER(a.title)" + direction + ",a.title" + direction + ",i.content_id" + direction, nil, nil
	case LibraryByAuthor:
		return " ORDER BY COALESCE(u.username,'')" + direction + "," + libraryDateSQL + " DESC,i.content_id DESC", nil, nil
	}
	return "", nil, ErrInvalid
}

// ContentLibrary returns one numbered page of active or trashed items with
// their authors, dates, categories and the states of their translations.
func (s *Store) ContentLibrary(ctx context.Context, q ContentLibraryQuery) (ContentLibraryPage, error) {
	page := ContentLibraryPage{Items: []ContentLibraryItem{}}
	if q.Scope.SiteID == uuid.Nil || q.Limit < 1 || q.Limit > MaxLibraryPageSize || q.Offset < 0 || q.Offset > MaxLibraryOffset ||
		!ValidLibraryStatus(q.Status) || (q.Status == LibraryMine && q.ActorID == uuid.Nil) ||
		(q.Scope.TypeKey != "" && ValidateEditorialTypeKey(q.Scope.TypeKey) != nil) {
		return page, ErrInvalid
	}
	words, err := querySearchTerms(q.Search)
	if err != nil || (len(words) > 0 && q.Status == LibraryTrash) {
		return page, ErrInvalid
	}
	searchForRank := ""
	if len(words) > 0 {
		searchForRank = q.Search
	}
	order, orderArgs, err := libraryOrder(q.OrderBy, q.Descending, searchForRank)
	if err != nil {
		return page, err
	}
	location := time.UTC
	if q.Month != "" {
		if location, err = s.siteLocation(ctx, q.Scope.SiteID); err != nil {
			return page, err
		}
	}
	where, args, err := s.libraryWhere(q, words, location)
	if err != nil {
		return page, err
	}
	if err = s.db.QueryRowContext(ctx, s.bind("SELECT COUNT(*)"+libraryFromSQL+where), args...).Scan(&page.Total); err != nil {
		return page, err
	}
	if page.Total == 0 || int64(q.Offset) >= page.Total {
		return page, nil
	}
	query := `SELECT i.content_id,i.type_id,i.garden_id,i.locale,i.concurrency_version,i.draft_revision,i.publication_generation,i.trashed,
		p.revision,p.visibility,p.canonical_path,rr.normalized_path,
		CASE WHEN rr.normalized_path IS NOT NULL AND EXISTS (
			SELECT 1 FROM routes r WHERE r.site_id=rr.site_id AND r.host_id=rr.host_id AND r.normalized_path=rr.normalized_path
		) THEN 1 ELSE 0 END,
		t.api_key,a.title,a.slug,i.owner_id,COALESCE(u.username,''),a.created_at,
		p.published_at,sc.due_at,sc.action,COALESCE(sc.generation,0),i.translation_group_id` + libraryFromSQL +
		` LEFT JOIN retained_article_routes rr ON p.content_id IS NULL AND rr.content_id=i.content_id AND rr.site_id=i.site_id AND rr.kind='canonical'` +
		` LEFT JOIN site_users u ON u.site_id=i.site_id AND u.user_id=i.owner_id` + where + order + " LIMIT ? OFFSET ?"
	queryArgs := make([]any, 0, len(args)+len(orderArgs)+2)
	queryArgs = append(queryArgs, args...)
	queryArgs = append(queryArgs, orderArgs...)
	queryArgs = append(queryArgs, q.Limit, q.Offset)
	rows, err := s.db.QueryContext(ctx, s.bind(query), queryArgs...)
	if err != nil {
		return page, err
	}
	defer rows.Close()
	for rows.Next() {
		var item ContentLibraryItem
		var published, due sql.NullTime
		var action, lastPath sql.NullString
		var lastPathTaken int
		if err = rows.Scan(&item.ContentID, &item.TypeID, &item.GardenID, &item.Locale, &item.Version, &item.DraftRevision, &item.Generation, &item.Trashed,
			&item.PublishedRevision, &item.Visibility, &item.Path, &lastPath, &lastPathTaken, &item.TypeKey, &item.Title, &item.Slug, &item.OwnerID, &item.Author,
			&item.ModifiedAt, &published, &due, &action, &item.ScheduleGeneration, &item.translationGroup); err != nil {
			return page, err
		}
		item.TranslationGroupID = item.translationGroup
		item.LastPath = lastPath.String
		item.LastPathTaken = lastPathTaken != 0
		item.ModifiedAt = item.ModifiedAt.UTC()
		if published.Valid {
			at := published.Time.UTC()
			item.PublishedAt = &at
		}
		if due.Valid {
			at := due.Time.UTC()
			item.ScheduledAt, item.ScheduleAction = &at, action.String
		}
		item.Categories, item.Translations = []LibraryTerm{}, []LibraryTranslation{}
		page.Items = append(page.Items, item)
	}
	if err = rows.Err(); err != nil {
		return page, err
	}
	rows.Close()
	for i := range page.Items {
		if page.Items[i].LastPath != "" && !page.Items[i].LastPathTaken {
			claimed, err := s.archiveClaimsPathForHost(ctx, s.db, q.Scope.SiteID, page.Items[i].GardenID, page.Items[i].LastPath)
			if err != nil {
				return page, err
			}
			page.Items[i].LastPathTaken = claimed
		}
	}
	if err = s.libraryCategories(ctx, q.Scope.SiteID, page.Items); err != nil {
		return page, err
	}
	return page, s.libraryTranslations(ctx, q.Scope, page.Items)
}

func placeholders(n int) string {
	return strings.TrimSuffix(strings.Repeat("?,", n), ",")
}

func (s *Store) libraryCategories(ctx context.Context, site uuid.UUID, items []ContentLibraryItem) error {
	if len(items) == 0 {
		return nil
	}
	index := make(map[uuid.UUID]int, len(items))
	args := []any{s.id(site)}
	for i, item := range items {
		index[item.ContentID] = i
		args = append(args, s.id(item.ContentID))
	}
	// Assignments exist only for terms localized in the revision's locale.
	query := `SELECT ta.content_id,ta.term_id,l.label FROM term_assignments ta
		JOIN content_items i ON i.content_id=ta.content_id AND i.site_id=ta.site_id AND i.draft_revision=ta.revision
		JOIN taxonomy_localizations l ON l.site_id=ta.site_id AND l.term_id=ta.term_id AND l.locale=i.locale AND l.kind='category'
		WHERE ta.site_id=? AND ta.content_id IN (` + placeholders(len(items)) + `) ORDER BY ta.content_id,l.label,ta.term_id`
	rows, err := s.db.QueryContext(ctx, s.bind(query), args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	budget := contentCollectionBudget{remaining: ContentCollectionResponseLimit}
	for rows.Next() {
		var content uuid.UUID
		var term LibraryTerm
		if err = rows.Scan(&content, &term.TermID, &term.Label); err != nil {
			return err
		}
		if i, ok := index[content]; ok {
			if err := appendCollectionValue(&budget, &items[i].Categories, term); err != nil {
				return err
			}
		}
	}
	return rows.Err()
}

// libraryTranslations follows EditorialTranslations: a locale grant sees only
// its own locale and a key restricted to one article sees no other identity.
func (s *Store) libraryTranslations(ctx context.Context, scope EditorialScope, items []ContentLibraryItem) error {
	if len(items) == 0 || scope.ContentID != uuid.Nil {
		return nil
	}
	groups := []uuid.UUID{}
	for _, item := range items {
		if !slices.Contains(groups, item.translationGroup) {
			groups = append(groups, item.translationGroup)
		}
	}
	args := []any{s.id(scope.SiteID)}
	for _, group := range groups {
		args = append(args, s.id(group))
	}
	query := `SELECT i.translation_group_id,i.content_id,i.locale,a.title,p.visibility,CASE WHEN sc.content_id IS NULL THEN 0 ELSE 1 END` +
		libraryFromSQL + ` WHERE i.site_id=? AND i.trashed=FALSE AND i.translation_group_id IN (` + placeholders(len(groups)) + `)`
	if clause, reachArgs := s.reachWhere(scope.effectiveReach(), "i"); clause != "" {
		query += " AND " + clause
		args = append(args, reachArgs...)
	}
	rows, err := s.db.QueryContext(ctx, s.bind(query+" ORDER BY i.locale,i.content_id"), args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	budget := contentCollectionBudget{remaining: ContentCollectionResponseLimit}
	for rows.Next() {
		var group uuid.UUID
		var sibling LibraryTranslation
		var visibility sql.NullString
		var scheduled int
		if err = rows.Scan(&group, &sibling.ContentID, &sibling.Locale, &sibling.Title, &visibility, &scheduled); err != nil {
			return err
		}
		sibling.State = libraryState(visibility, scheduled == 1)
		for i := range items {
			if items[i].translationGroup == group && items[i].ContentID != sibling.ContentID {
				if err := appendCollectionValue(&budget, &items[i].Translations, sibling); err != nil {
					return err
				}
			}
		}
	}
	return rows.Err()
}

func libraryState(visibility sql.NullString, scheduled bool) string {
	switch {
	case visibility.Valid && visibility.String == "public":
		return "published"
	case visibility.Valid:
		return "private"
	case scheduled:
		return "scheduled"
	}
	return "draft"
}

// ContentLibraryFilters counts the status views and lists the authors, months,
// locales and categories of the active items in scope. Trash is counted only
// when the caller may open it.
func (s *Store) ContentLibraryFilters(ctx context.Context, scope EditorialScope, actor uuid.UUID, countTrash bool) (ContentLibraryFilters, error) {
	return s.ContentLibraryFilterPage(ctx, scope, actor, countTrash, "")
}

// ContentLibraryFilterPage continues authors, months and categories in parallel.
func (s *Store) ContentLibraryFilterPage(ctx context.Context, scope EditorialScope, actor uuid.UUID, countTrash bool, after string) (ContentLibraryFilters, error) {
	result := ContentLibraryFilters{Authors: []LibraryAuthor{}, Months: []string{}, Locales: []string{}, Categories: []LibraryCategory{}}
	cursor, err := parseLibraryFilterCursor(after)
	if err != nil {
		return result, err
	}
	var next libraryFilterCursor
	if scope.SiteID == uuid.Nil || actor == uuid.Nil || (scope.TypeKey != "" && ValidateEditorialTypeKey(scope.TypeKey) != nil) {
		return result, ErrInvalid
	}
	where, args := s.libraryScope(scope, false)
	counts := `SELECT COUNT(*),
		COALESCE(SUM(CASE WHEN i.owner_id=? THEN 1 ELSE 0 END),0),
		COALESCE(SUM(CASE WHEN p.visibility='public' THEN 1 ELSE 0 END),0),
		COALESCE(SUM(CASE WHEN p.content_id IS NULL AND sc.content_id IS NULL THEN 1 ELSE 0 END),0),
		COALESCE(SUM(CASE WHEN sc.content_id IS NOT NULL THEN 1 ELSE 0 END),0),
		COALESCE(SUM(CASE WHEN p.visibility='private' THEN 1 ELSE 0 END),0)` + libraryFromSQL + where
	c := &result.Counts
	if err := s.db.QueryRowContext(ctx, s.bind(counts), append([]any{s.id(actor)}, args...)...).
		Scan(&c.All, &c.Mine, &c.Published, &c.Drafts, &c.Scheduled, &c.Private); err != nil {
		return result, err
	}
	if countTrash {
		trashWhere, trashArgs := s.libraryScope(scope, true)
		var trash int64
		if err := s.db.QueryRowContext(ctx, s.bind("SELECT COUNT(*)"+libraryFromSQL+trashWhere), trashArgs...).Scan(&trash); err != nil {
			return result, err
		}
		c.Trash = &trash
	}
	if c.All == 0 {
		return result, nil
	}
	if after == "" || cursor.Author != nil {
		if err := s.libraryAuthors(ctx, where, args, cursor.Author, &result, &next); err != nil {
			return result, err
		}
	}
	if after == "" || cursor.Month != "" {
		location, err := s.siteLocation(ctx, scope.SiteID)
		if err != nil {
			return result, err
		}
		if err := s.libraryMonths(ctx, where, args, location, cursor.Month, &result, &next); err != nil {
			return result, err
		}
	}
	rows, err := s.db.QueryContext(ctx, s.bind("SELECT DISTINCT i.locale"+libraryFromSQL+where+" ORDER BY i.locale"), args...)
	if err != nil {
		return result, err
	}
	defer rows.Close()
	budget := contentCollectionBudget{remaining: ContentCollectionResponseLimit}
	for rows.Next() {
		var locale string
		if err = rows.Scan(&locale); err != nil {
			return result, err
		}
		if err := appendCollectionValue(&budget, &result.Locales, locale); err != nil {
			return result, err
		}
	}
	if err = rows.Err(); err != nil {
		return result, err
	}
	rows.Close()
	if after == "" || cursor.Category != uuid.Nil {
		if err := s.libraryCategoryChoices(ctx, where, args, cursor.Category, &result, &next); err != nil {
			return result, err
		}
	}
	result.Next, err = next.encode()
	return result, err
}

func (s *Store) libraryAuthors(ctx context.Context, where string, args []any, after *LibraryAuthor, result *ContentLibraryFilters, next *libraryFilterCursor) error {
	args = slices.Clone(args)
	if after != nil {
		where += ` AND (COALESCE(u.username,'')>? OR (COALESCE(u.username,'')=? AND i.owner_id>?))`
		args = append(args, after.Username, after.Username, s.id(after.UserID))
	}
	query := `SELECT DISTINCT i.owner_id,COALESCE(u.username,'') AS username` + libraryFromSQL +
		` LEFT JOIN site_users u ON u.site_id=i.site_id AND u.user_id=i.owner_id` + where + " ORDER BY username,i.owner_id LIMIT ?"
	rows, err := s.db.QueryContext(ctx, s.bind(query), append(args, maxLibraryAuthors+1)...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var author LibraryAuthor
		if err = rows.Scan(&author.UserID, &author.Username); err != nil {
			return err
		}
		if len(result.Authors) == maxLibraryAuthors {
			next.Author = &result.Authors[maxLibraryAuthors-1]
			break
		}
		result.Authors = append(result.Authors, author)
	}
	return rows.Err()
}

// A UTC day can straddle a local month boundary. Its earliest and latest
// instants capture both populated months without sampling boundary rows or
// depending on database time zone tables. Grouping in SQL bounds the result
// to at most 33 UTC dates per local month including both adjacent dates.
func (s *Store) libraryMonths(ctx context.Context, where string, args []any, location *time.Location, after string, result *ContentLibraryFilters, next *libraryFilterCursor) error {
	if after != "" {
		before, _, err := libraryMonthBounds(after, location)
		if err != nil {
			return err
		}
		where += " AND " + libraryDateSQL + "<?"
		args = append(slices.Clone(args), before)
	}
	query := `SELECT MIN(d),MAX(d) FROM (SELECT ` + libraryDateSQL + ` AS d` + libraryFromSQL + where +
		`) dated GROUP BY EXTRACT(YEAR FROM d),EXTRACT(MONTH FROM d),EXTRACT(DAY FROM d)
		ORDER BY MAX(d) DESC LIMIT ?`
	rows, err := s.db.QueryContext(ctx, s.bind(query), append(slices.Clone(args), 33*(maxLibraryMonths+1))...)
	if err != nil {
		return err
	}
	defer rows.Close()
	months := map[string]bool{}
	for rows.Next() {
		var first, last time.Time
		if err = rows.Scan(&first, &last); err != nil {
			return err
		}
		months[first.In(location).Format("2006-01")] = true
		months[last.In(location).Format("2006-01")] = true
		if len(months) > maxLibraryMonths {
			break
		}
	}
	if err = rows.Err(); err != nil {
		return err
	}
	for month := range months {
		result.Months = append(result.Months, month)
	}
	slices.SortFunc(result.Months, func(a, b string) int { return strings.Compare(b, a) })
	if len(result.Months) > maxLibraryMonths {
		result.Months = result.Months[:maxLibraryMonths]
		next.Month = result.Months[maxLibraryMonths-1]
	}
	return nil
}

func (s *Store) libraryCategoryChoices(ctx context.Context, where string, args []any, after uuid.UUID, result *ContentLibraryFilters, next *libraryFilterCursor) error {
	query := `SELECT l.term_id,l.locale,l.label FROM taxonomy_localizations l WHERE l.site_id=? AND l.kind='category' AND l.term_id IN (
		SELECT ta.term_id FROM term_assignments ta WHERE ta.site_id=? AND EXISTS (SELECT 1` + libraryFromSQL + where +
		` AND i.content_id=ta.content_id AND i.draft_revision=ta.revision))`
	if after != uuid.Nil {
		query += " AND l.term_id>?"
		args = append(slices.Clone(args), s.id(after))
	}
	query += " ORDER BY l.term_id,l.locale"
	site := args[0]
	rows, err := s.db.QueryContext(ctx, s.bind(query), append([]any{site, site}, args...)...)
	if err != nil {
		return err
	}
	defer rows.Close()
	budget := contentCollectionBudget{remaining: ContentCollectionResponseLimit}
	for rows.Next() {
		var term uuid.UUID
		var locale, label string
		if err = rows.Scan(&term, &locale, &label); err != nil {
			return err
		}
		last := len(result.Categories) - 1
		if last < 0 || result.Categories[last].TermID != term {
			if len(result.Categories) == maxLibraryCategories {
				next.Category = result.Categories[last].TermID
				break
			}
			result.Categories = append(result.Categories, LibraryCategory{TermID: term, Labels: map[string]string{}})
			last++
		}
		if err := budget.admit(map[string]string{locale: label}); err != nil {
			return err
		}
		result.Categories[last].Labels[locale] = label
	}
	return rows.Err()
}
