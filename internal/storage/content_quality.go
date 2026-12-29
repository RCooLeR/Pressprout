package storage

import (
	"context"
	"database/sql"
	"errors"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/builtinmodules"
)

var ErrQualityForbidden = errors.New("content quality action is forbidden")
var ErrQualityStale = errors.New("content quality finding has changed")

// Keep SQL packets small across all three engines. The source document already
// bounds total findings. Splitting statements must not split the transaction.
const qualityBatchSize = 200

type QualityCandidate struct {
	Rule, Occurrence, Path string
}

type QualityCheck struct {
	SiteID, ActorID, ContentID uuid.UUID
	Revision, ExpectedVersion  int64
	CompleteRules              []string
	Findings                   []QualityCandidate
	// URL baselines are operator-selected subsets. A successful check may
	// resolve only these identities, including when it found no mismatch.
	ObservedURLs []string
	ClearedLinks []string
	// Non-nil only when the document provides every occurrence identity.
	UncheckedOccurrences map[string]bool
}

type QualityCheckResult struct {
	Revision      int64    `json:"revision"`
	Created       int      `json:"created"`
	Reopened      int      `json:"reopened"`
	Resolved      int      `json:"resolved"`
	Retained      int      `json:"retained"`
	CompleteRules []string `json:"complete_rules"`
}

type QualityFinding struct {
	ID               uuid.UUID  `json:"id"`
	ContentID        uuid.UUID  `json:"content_id"`
	Title            string     `json:"title"`
	Locale           string     `json:"locale"`
	Rule             string     `json:"rule"`
	Occurrence       string     `json:"occurrence"`
	Path             string     `json:"path,omitempty"`
	State            string     `json:"state"`
	Version          int64      `json:"version"`
	FirstRevision    int64      `json:"first_revision"`
	CheckedRevision  int64      `json:"checked_revision"`
	CurrentRevision  int64      `json:"current_revision"`
	AssigneeID       *uuid.UUID `json:"assignee_id,omitempty"`
	AssigneeUsername string     `json:"assignee_username,omitempty"`
	OpenedAt         time.Time  `json:"opened_at"`
	CheckedAt        time.Time  `json:"checked_at"`
	ResolvedAt       *time.Time `json:"resolved_at,omitempty"`
	CanAssign        bool       `json:"can_assign"`
}

type QualityQuery struct {
	SiteID, ActorID, ContentID, After uuid.UUID
	State, Rule, Locale               string
	CredentialLocale                  string  // A credential can be narrower than the actor's site grant.
	Access                            *Access // Optional narrowed credential access (OAuth agent / personal key).
	AssignedToMe                      bool
	Limit                             int
}

type QualityAssignment struct {
	SiteID, ActorID, ContentID, FindingID, AssigneeID uuid.UUID
	ExpectedVersion                                   int64
}

type QualityAssignee struct {
	ID       uuid.UUID `json:"id"`
	Username string    `json:"username"`
}

func ValidQualityRule(rule string) bool {
	switch rule {
	case "missing_alt", "broken_local_link", "overdue_review", "stale_translation", "url_baseline":
		return true
	default:
		return false
	}
}

func qualityCandidates(in QualityCheck) (map[string]map[string]QualityCandidate, error) {
	if in.SiteID == uuid.Nil || in.ActorID == uuid.Nil || in.ContentID == uuid.Nil || in.Revision < 1 ||
		in.ExpectedVersion < 0 || len(in.CompleteRules) > 5 || len(in.ObservedURLs) > qualityBatchSize {
		return nil, ErrInvalid
	}
	observed := make(map[string]bool, len(in.ObservedURLs))
	for _, id := range in.ObservedURLs {
		if !fileText(id, 256) || observed[id] {
			return nil, ErrInvalid
		}
		observed[id] = true
	}
	if (len(observed) > 0) != slices.Contains(in.CompleteRules, "url_baseline") {
		return nil, ErrInvalid
	}
	if len(observed) > 0 && len(in.CompleteRules) != 1 {
		return nil, ErrInvalid
	}
	rules := make(map[string]map[string]QualityCandidate)
	for _, rule := range in.CompleteRules {
		if !ValidQualityRule(rule) || rules[rule] != nil {
			return nil, ErrInvalid
		}
		rules[rule] = make(map[string]QualityCandidate)
	}
	if len(in.ClearedLinks) > 0 || in.UncheckedOccurrences != nil {
		if len(observed) != 0 || rules["broken_local_link"] != nil {
			return nil, ErrInvalid
		}
		rules["broken_local_link"] = make(map[string]QualityCandidate)
		for _, id := range in.ClearedLinks {
			if !fileText(id, 256) {
				return nil, ErrInvalid
			}
		}
	}
	for _, candidate := range in.Findings {
		if candidate.Rule == "url_baseline" && !observed[candidate.Occurrence] {
			return nil, ErrInvalid
		}
		if !ValidQualityRule(candidate.Rule) || !fileText(candidate.Occurrence, 256) ||
			(candidate.Path != "" && (!fileText(candidate.Path, 1024) || !strings.HasPrefix(candidate.Path, "/") ||
				strings.HasPrefix(candidate.Path, "//") || strings.ContainsAny(candidate.Path, "?#\\"))) {
			return nil, ErrInvalid
		}
		findings := rules[candidate.Rule]
		if findings == nil {
			// A temporary failure at one URL or an unread section does not
			// invalidate a definite finding elsewhere. Partial checks may
			// update observed occurrences.
			if (candidate.Rule != "broken_local_link" && candidate.Rule != "missing_alt") || len(observed) != 0 {
				continue
			}
			findings = make(map[string]QualityCandidate)
			rules[candidate.Rule] = findings
		}
		if _, exists := findings[candidate.Occurrence]; exists {
			return nil, ErrInvalid
		}
		findings[candidate.Occurrence] = candidate
	}
	return rules, nil
}

func (s *Store) qualityGrant(ctx context.Context, tx *sql.Tx, site, actor uuid.UUID) (UserGrant, error) {
	grant, err := s.lockSiteUserGrant(ctx, tx, site, actor)
	if errors.Is(err, ErrNotFound) {
		return UserGrant{}, ErrQualityForbidden
	}
	return grant, err
}

func canEditQuality(grant UserGrant, target Target) bool {
	acc := grant.Access()
	return acc.Item(CapReadDraft, target) && acc.Item(CapContent, target)
}

// canEditSEO reports whether the grant may change an article's SEO fields.
func canEditSEO(grant UserGrant, target Target) bool {
	return grant.Access().Item(CapSEO, target)
}

// ReconcileContentQuality records observed failures for the exact saved draft.
// Only a complete rule or an explicitly observed occurrence can close findings.
func (s *Store) ReconcileContentQuality(ctx context.Context, in QualityCheck) (QualityCheckResult, error) {
	return s.reconcileContentQuality(ctx, in, nil, false)
}

func (s *Store) reconcileContentQuality(ctx context.Context, in QualityCheck, work *QualityWork, retry bool) (QualityCheckResult, error) {
	_, err := qualityCandidates(in)
	if err != nil {
		return QualityCheckResult{}, err
	}
	result := QualityCheckResult{Revision: in.Revision}
	err = s.runWrite(ctx, func(tx *sql.Tx) error {
		grant, err := s.qualityGrant(ctx, tx, in.SiteID, in.ActorID)
		if err != nil {
			return err
		}
		if err := s.requireBuiltinModule(ctx, tx, builtinmodules.Quality); err != nil {
			return err
		}
		item, err := s.lockPublicationVersion(ctx, tx, PublicationChange{SiteID: in.SiteID, ContentID: in.ContentID, ActorID: in.ActorID}, true)
		if err != nil {
			return err
		}
		if !canEditQuality(grant, item.target()) {
			return ErrQualityForbidden
		}
		if item.trashed {
			return ErrNotFound
		}
		if item.draftRevision != in.Revision || (in.ExpectedVersion != 0 && in.ExpectedVersion != item.ExpectedVersion) {
			return ErrConflict
		}
		if work != nil {
			// The item lock guards the checked revision and route. Reserve
			// the live lease before writing findings in this transaction.
			if err := s.finishQualityWork(ctx, tx, *work, retry); err != nil {
				return err
			}
		}
		report := in
		report.CompleteRules = slices.Clone(in.CompleteRules)
		report.Findings = slices.Clone(in.Findings)
		if len(in.ObservedURLs) == 0 {
			policy, err := s.readQualityPolicy(ctx, tx, in.SiteID, in.ContentID)
			if err != nil {
				return err
			}
			s.appendQualityPolicyFindings(policy, &report)
		}
		return s.reconcileQualityReport(ctx, tx, report, &result)
	})
	if err != nil {
		return QualityCheckResult{}, err
	}
	return result, nil
}

func (s *Store) reconcileQualityReport(ctx context.Context, tx *sql.Tx, report QualityCheck, result *QualityCheckResult) error {
	rules, err := qualityCandidates(report)
	if err != nil {
		return err
	}
	slices.Sort(report.CompleteRules)
	*result = QualityCheckResult{Revision: report.Revision, CompleteRules: report.CompleteRules}
	if result.CompleteRules == nil {
		result.CompleteRules = []string{}
	}
	now := s.now().UTC().Truncate(time.Microsecond)
	for _, rule := range slices.Sorted(maps.Keys(rules)) {
		if err := s.reconcileQualityRule(ctx, tx, report, rule, rules[rule], now, result); err != nil {
			return err
		}
	}
	return nil
}

type qualityPrior struct {
	id         uuid.UUID
	occurrence string
	state      string
	path       string
	revision   int64
}

func (s *Store) priorQualityFindings(ctx context.Context, tx *sql.Tx, in QualityCheck, rule string, observed []string) (map[string]qualityPrior, error) {
	previous := make(map[string]qualityPrior)
	includeOpen := slices.Contains(in.CompleteRules, rule) && rule != "url_baseline" || rule == "broken_local_link" && in.UncheckedOccurrences != nil
	for includeOpen || len(observed) != 0 {
		args := []any{s.id(in.SiteID), s.id(in.ContentID), rule}
		var predicates []string
		if includeOpen {
			// Only the first query needs every outstanding occurrence in scope.
			predicates = append(predicates, "state='open'")
			includeOpen = false
		}
		n := min(len(observed), qualityBatchSize)
		if n > 0 {
			predicates = append(predicates, "occurrence IN ("+strings.Repeat("?,", n-1)+"?)")
			for _, occurrence := range observed[:n] {
				args = append(args, occurrence)
			}
			observed = observed[n:]
		}
		query := `SELECT finding_id,occurrence,state,target_path,checked_revision FROM content_quality_findings
			WHERE site_id=? AND content_id=? AND rule=? AND (` + strings.Join(predicates, " OR ") + ")"
		rows, err := tx.QueryContext(ctx, s.bind(query), args...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var row qualityPrior
			if err := rows.Scan(&row.id, &row.occurrence, &row.state, &row.path, &row.revision); err != nil {
				rows.Close()
				return nil, err
			}
			if rule == "broken_local_link" && in.UncheckedOccurrences[row.occurrence] {
				continue
			}
			previous[row.occurrence] = row
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return nil, err
		}
	}
	return previous, nil
}

func (s *Store) reconcileQualityRule(ctx context.Context, tx *sql.Tx, in QualityCheck, rule string,
	candidates map[string]QualityCandidate, now time.Time, result *QualityCheckResult) error {
	keys := slices.Sorted(maps.Keys(candidates))
	observed := keys
	if rule == "url_baseline" {
		observed = in.ObservedURLs
	} else if rule == "broken_local_link" {
		observed = append(keys, in.ClearedLinks...)
	}
	previous, err := s.priorQualityFindings(ctx, tx, in, rule, observed)
	if err != nil {
		return err
	}
	var newFindings []QualityCandidate
	for _, occurrence := range keys {
		candidate := candidates[occurrence]
		prior, exists := previous[occurrence]
		if !exists {
			newFindings = append(newFindings, candidate)
			continue
		}
		delete(previous, occurrence)
		if prior.state == "resolved" {
			result.Reopened++
		} else {
			result.Retained++
		}
		if prior.state == "open" && prior.path == candidate.Path && prior.revision == in.Revision {
			continue
		}
		_, err = tx.ExecContext(ctx, s.bind(`UPDATE content_quality_findings SET state='open',target_path=?,checked_revision=?,
			checked_at=?,resolved_at=NULL,finding_version=finding_version+1 WHERE site_id=? AND finding_id=?`),
			candidate.Path, in.Revision, now, s.id(in.SiteID), s.id(prior.id))
		if err != nil {
			return err
		}
	}
	for batch := range slices.Chunk(newFindings, qualityBatchSize) {
		const tuple = "(?,?,?,?,?,?,'open',1,?,?,?,?)"
		args := make([]any, 0, 10*len(batch))
		for _, candidate := range batch {
			id, err := uuid.NewV7()
			if err != nil {
				return err
			}
			args = append(args, s.id(in.SiteID), s.id(id), s.id(in.ContentID), rule, candidate.Occurrence, candidate.Path, in.Revision, in.Revision, now, now)
		}
		query := `INSERT INTO content_quality_findings
			(site_id,finding_id,content_id,rule,occurrence,target_path,state,finding_version,first_revision,checked_revision,opened_at,checked_at)
			VALUES ` + strings.Repeat(tuple+",", len(batch)-1) + tuple
		if _, err := tx.ExecContext(ctx, s.bind(query), args...); err != nil {
			return err
		}
		result.Created += len(batch)
	}
	for batch := range slices.Chunk(slices.Sorted(maps.Keys(previous)), qualityBatchSize) {
		args := []any{in.Revision, now, now, s.id(in.SiteID)}
		for _, key := range batch {
			args = append(args, s.id(previous[key].id))
		}
		query := `UPDATE content_quality_findings SET state='resolved',checked_revision=?,checked_at=?,
			resolved_at=?,finding_version=finding_version+1 WHERE site_id=? AND finding_id IN (` + strings.Repeat("?,", len(batch)-1) + "?)"
		_, err := tx.ExecContext(ctx, s.bind(query), args...)
		if err != nil {
			return err
		}
		result.Resolved += len(batch)
	}
	return nil
}

const qualityFindingSelect = `SELECT f.finding_id,f.content_id,c.garden_id,c.type_id,c.owner_id,a.title,c.locale,f.rule,f.occurrence,f.target_path,f.state,f.finding_version,
	f.first_revision,f.checked_revision,c.draft_revision,f.assignee_id,u.username,f.opened_at,f.checked_at,f.resolved_at`
const qualityFindingJoins = ` FROM content_quality_findings f
	JOIN content_items c ON c.site_id=f.site_id AND c.content_id=f.content_id
	JOIN content_types t ON t.site_id=c.site_id AND t.type_id=c.type_id AND t.provisioning_state='active'
	JOIN article_revisions a ON a.content_id=c.content_id AND a.revision=c.draft_revision
	LEFT JOIN site_users u ON u.site_id=f.site_id AND u.user_id=f.assignee_id`

func scanQualityFinding(row interface{ Scan(...any) error }, grant UserGrant) (QualityFinding, error) {
	finding, _, err := scanQualityFindingWithTarget(row, grant)
	return finding, err
}

func scanQualityFindingWithTarget(row interface{ Scan(...any) error }, grant UserGrant) (QualityFinding, Target, error) {
	var finding QualityFinding
	var gardenID, typeID, ownerID uuid.UUID
	var assignee uuid.NullUUID
	var username sql.NullString
	var resolved sql.NullTime
	err := row.Scan(&finding.ID, &finding.ContentID, &gardenID, &typeID, &ownerID, &finding.Title, &finding.Locale, &finding.Rule, &finding.Occurrence,
		&finding.Path, &finding.State, &finding.Version, &finding.FirstRevision, &finding.CheckedRevision, &finding.CurrentRevision,
		&assignee, &username, &finding.OpenedAt, &finding.CheckedAt, &resolved)
	if assignee.Valid {
		finding.AssigneeID, finding.AssigneeUsername = &assignee.UUID, username.String
		if !username.Valid {
			finding.AssigneeUsername = "Erased account"
		}
	}
	if resolved.Valid {
		utc := resolved.Time.UTC()
		finding.ResolvedAt = &utc
	}
	finding.OpenedAt, finding.CheckedAt = finding.OpenedAt.UTC(), finding.CheckedAt.UTC()
	target := TargetFor(gardenID, finding.Locale, typeID, ownerID)
	finding.CanAssign = canEditQuality(grant, target)
	return finding, target, err
}

func (s *Store) ContentQualityFindings(ctx context.Context, in QualityQuery) ([]QualityFinding, error) {
	if in.SiteID == uuid.Nil || in.ActorID == uuid.Nil || in.Limit < 1 || in.Limit > 101 ||
		(in.State != "" && in.State != "open" && in.State != "resolved") || (in.Rule != "" && !ValidQualityRule(in.Rule)) {
		return nil, ErrInvalid
	}
	if in.Locale != "" {
		locale, err := normalizeLocale(in.Locale)
		if err != nil {
			return nil, err
		}
		in.Locale = locale
	}
	if in.CredentialLocale != "" {
		if in.Locale != "" && in.Locale != in.CredentialLocale {
			return nil, ErrQualityForbidden
		}
		in.Locale = in.CredentialLocale
	}
	var result []QualityFinding
	err := s.runWrite(ctx, func(tx *sql.Tx) error {
		grant, err := s.qualityGrant(ctx, tx, in.SiteID, in.ActorID)
		if err != nil {
			return err
		}
		reach := grant.Access().Reach(CapReadDraft)
		if in.Access != nil {
			narrowed := in.Access.Reach(CapReadDraft)
			if narrowed.Empty() {
				return ErrQualityForbidden
			}
			reach = narrowed
		}
		if reach.Empty() || (in.Locale != "" && !reach.covers(in.Locale)) {
			return ErrQualityForbidden
		}
		query, args := s.qualityQuery(in, reach.Narrow(in.Locale))
		rows, err := tx.QueryContext(ctx, s.bind(query), args...)
		if err != nil {
			return err
		}
		defer rows.Close()
		result = make([]QualityFinding, 0, in.Limit)
		dbAcc := grant.Access()
		for rows.Next() {
			finding, target, err := scanQualityFindingWithTarget(rows, grant)
			if err != nil {
				return err
			}
			if !dbAcc.Item(CapReadDraft, target) {
				continue
			}
			if in.Access != nil && !in.Access.Item(CapReadDraft, target) {
				continue
			}
			result = append(result, finding)
		}
		return rows.Err()
	})
	return result, err
}

func (s *Store) qualityQuery(in QualityQuery, reach Reach) (string, []any) {
	query := qualityFindingSelect + qualityFindingJoins + " WHERE f.site_id=? AND c.trashed=FALSE"
	args := []any{s.id(in.SiteID)}
	if in.ContentID != uuid.Nil {
		query += " AND f.content_id=?"
		args = append(args, s.id(in.ContentID))
	}
	if clause, reachArgs := s.reachWhere(reach, "c"); clause != "" {
		query += " AND " + clause
		args = append(args, reachArgs...)
	}
	if in.State != "" {
		query += " AND f.state=?"
		args = append(args, in.State)
	}
	if in.Rule != "" {
		query += " AND f.rule=?"
		args = append(args, in.Rule)
	}
	if in.AssignedToMe {
		query += " AND f.assignee_id=?"
		args = append(args, s.id(in.ActorID))
	}
	if in.After != uuid.Nil {
		query += " AND f.finding_id<?"
		args = append(args, s.id(in.After))
	}
	return query + " ORDER BY f.finding_id DESC LIMIT ?", append(args, in.Limit)
}

func (s *Store) SetContentQualityAssignee(ctx context.Context, in QualityAssignment) (QualityFinding, error) {
	if in.SiteID == uuid.Nil || in.ActorID == uuid.Nil || in.ContentID == uuid.Nil ||
		in.FindingID == uuid.Nil || in.ExpectedVersion < 1 {
		return QualityFinding{}, ErrInvalid
	}
	var result QualityFinding
	err := s.runWrite(ctx, func(tx *sql.Tx) error {
		grant, err := s.qualityGrant(ctx, tx, in.SiteID, in.ActorID)
		if err != nil {
			return err
		}
		var assignee UserGrant
		if in.AssigneeID != uuid.Nil {
			assignee, err = s.qualityGrant(ctx, tx, in.SiteID, in.AssigneeID)
			if err != nil {
				return err
			}
		}
		item, err := s.lockPublicationVersion(ctx, tx, PublicationChange{SiteID: in.SiteID, ContentID: in.ContentID, ActorID: in.ActorID}, true)
		if err != nil {
			return err
		}
		if item.trashed {
			return ErrNotFound
		}
		target := item.target()
		if !canEditQuality(grant, target) ||
			(in.AssigneeID != uuid.Nil && !canEditQuality(assignee, target)) {
			return ErrQualityForbidden
		}
		query := s.bind(qualityFindingSelect + qualityFindingJoins + " WHERE f.site_id=? AND f.content_id=? AND f.finding_id=?")
		args := []any{s.id(in.SiteID), s.id(in.ContentID), s.id(in.FindingID)}
		result, err = scanQualityFinding(tx.QueryRowContext(ctx, query, args...), grant)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if result.Version != in.ExpectedVersion {
			return ErrQualityStale
		}
		var current uuid.UUID
		if result.AssigneeID != nil {
			current = *result.AssigneeID
		}
		if current == in.AssigneeID {
			return nil
		}
		_, err = tx.ExecContext(ctx, s.bind(`UPDATE content_quality_findings SET assignee_id=?,finding_version=finding_version+1
			WHERE site_id=? AND content_id=? AND finding_id=?`), s.nullableID(in.AssigneeID), args[0], args[1], args[2])
		if err != nil {
			return err
		}
		result, err = scanQualityFinding(tx.QueryRowContext(ctx, query, args...), grant)
		return err
	})
	if err != nil && !errors.Is(err, ErrQualityStale) {
		return QualityFinding{}, err
	}
	return result, err
}

func (s *Store) ContentQualityAssignees(ctx context.Context, site, actor, id, after uuid.UUID, limit int) ([]QualityAssignee, error) {
	if site == uuid.Nil || actor == uuid.Nil || id == uuid.Nil || limit < 1 || limit > 101 {
		return nil, ErrInvalid
	}
	var result []QualityAssignee
	err := s.runWrite(ctx, func(tx *sql.Tx) error {
		grant, err := s.qualityGrant(ctx, tx, site, actor)
		if err != nil {
			return err
		}
		var gardenID, typeID, ownerID uuid.UUID
		var locale string
		err = tx.QueryRowContext(ctx, s.bind(`SELECT c.garden_id,c.locale,c.type_id,c.owner_id FROM content_items c
			JOIN content_types t ON t.site_id=c.site_id AND t.type_id=c.type_id AND t.provisioning_state='active'
			WHERE c.site_id=? AND c.content_id=? AND c.trashed=FALSE`), s.id(site), s.id(id)).Scan(&gardenID, &locale, &typeID, &ownerID)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if !canEditQuality(grant, TargetFor(gardenID, locale, typeID, ownerID)) {
			return ErrQualityForbidden
		}
		holds, holdArgs := s.userHasArticleGrantLitSQL("u", gardenID, locale, typeID, ownerID, capContent, false, s.now().UTC())
		query := `SELECT u.user_id,u.username FROM site_users u
			WHERE u.site_id=? AND u.username IS NOT NULL AND u.erased_at IS NULL
			AND ` + holds
		args := append([]any{s.id(site)}, holdArgs...)
		if after != uuid.Nil {
			query += " AND u.user_id>?"
			args = append(args, s.id(after))
		}
		rows, err := tx.QueryContext(ctx, s.bind(query+" ORDER BY u.user_id LIMIT ?"), append(args, limit)...)
		if err != nil {
			return err
		}
		defer rows.Close()
		result = make([]QualityAssignee, 0, limit)
		for rows.Next() {
			var assignee QualityAssignee
			if err = rows.Scan(&assignee.ID, &assignee.Username); err != nil {
				return err
			}
			result = append(result, assignee)
		}
		return rows.Err()
	})
	return result, err
}
