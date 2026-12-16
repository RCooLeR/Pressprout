package storage

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/binary"
	"errors"
	"net/netip"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
)

const (
	DiscussionAuthorMaxBytes = 160
	DiscussionBodyMaxBytes   = 8000

	discussionRateWindowSeconds = 600
	discussionRateBuckets       = 4096
	discussionRateClientLimit   = 5
	discussionRateSiteLimit     = 120
)

var ErrDiscussionParentUnavailable = errors.New("reply target is no longer available")
var ErrDiscussionDuplicate = errors.New("identical comment already received")
var ErrDiscussionRateLimited = errors.New("discussion submission rate exceeded")

type DiscussionRateLimitError struct {
	RetryAfter int // seconds
}

func (e *DiscussionRateLimitError) Error() string { return ErrDiscussionRateLimited.Error() }
func (e *DiscussionRateLimitError) Unwrap() error { return ErrDiscussionRateLimited }

type DiscussionSubmission struct {
	SiteID, HostID, ContentID, ParentID, RequestID uuid.UUID
	AuthorName, Body                               string
	ClientIP                                       netip.Addr
}

// SubmitDiscussion records a visitor comment and its receipt in one transaction.
// The request identity remains valid after the comment has been moderated.
func (s *Store) SubmitDiscussion(ctx context.Context, in DiscussionSubmission) error {
	if in.SiteID == uuid.Nil || in.HostID == uuid.Nil || in.ContentID == uuid.Nil || in.RequestID == uuid.Nil ||
		!in.ClientIP.IsValid() || in.ClientIP.Zone() != "" {
		return ErrInvalid
	}
	in.AuthorName = strings.TrimSpace(in.AuthorName)
	in.Body = strings.TrimSpace(strings.ReplaceAll(strings.ReplaceAll(in.Body, "\r\n", "\n"), "\r", "\n"))
	if !validDiscussionSubmissionText(in.AuthorName, DiscussionAuthorMaxBytes, false) ||
		!validDiscussionSubmissionText(in.Body, DiscussionBodyMaxBytes, true) {
		return ErrInvalid
	}
	payload := discussionSubmissionHash(in.ParentID, in.AuthorName, in.Body)
	return s.runWrite(ctx, func(tx *sql.Tx) error {
		if err := s.checkDiscussionSubmissionTarget(ctx, tx, in); err != nil {
			return err
		}
		limits, err := s.lockDiscussionSubmissionLimits(ctx, tx, in.SiteID)
		if err != nil {
			return err
		}
		replay, err := s.checkDiscussionSubmissionReceipt(ctx, tx, in, payload)
		if err != nil || replay {
			return err
		}
		if in.ParentID != uuid.Nil {
			var status DiscussionStatus
			err = tx.QueryRowContext(ctx, s.bind(`SELECT status FROM discussion_comments
				WHERE site_id=? AND content_id=? AND comment_id=? FOR UPDATE`),
				s.id(in.SiteID), s.id(in.ContentID), s.id(in.ParentID)).Scan(&status)
			if errors.Is(err, sql.ErrNoRows) || (err == nil && status != DiscussionApproved) {
				return ErrDiscussionParentUnavailable
			}
			if err != nil {
				return err
			}
		}
		now := s.now().UTC().Truncate(time.Microsecond)
		if err := limits.accept(in.ClientIP, now.Unix()); err != nil {
			return err
		}
		id, err := s.newID()
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, s.bind(`INSERT INTO discussion_comments
			(site_id,content_id,comment_id,parent_id,status,kind,author_name,body,created_at,version)
			VALUES (?,?,?,?,?,?,?,?,?,1)`), s.id(in.SiteID), s.id(in.ContentID), s.id(id), s.nullableID(in.ParentID),
			DiscussionPending, DiscussionCommentKind, in.AuthorName, in.Body, now)
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, s.bind(`INSERT INTO discussion_submission_receipts
			(site_id,request_id,content_id,comment_id,payload_hash) VALUES (?,?,?,?,?)`),
			s.id(in.SiteID), s.id(in.RequestID), s.id(in.ContentID), s.id(id), payload[:])
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, s.bind(`UPDATE discussion_submission_limits SET
			window_start=?,bucket_key=?,bucket_counts=?,total=? WHERE site_id=?`),
			limits.windowStart, limits.key, limits.counts, limits.total, s.id(in.SiteID))
		if err != nil {
			return err
		}
		eventData := map[string]any{
			"comment_id": id,
			"content_id": in.ContentID,
			"status":     DiscussionPending,
			"created_at": now.Format(time.RFC3339),
		}
		if in.ParentID != uuid.Nil {
			eventData["parent_id"] = in.ParentID
		}
		return s.EnqueueWebhookEventTx(ctx, tx, in.SiteID, "comment.created", id.String(), eventData)
	})
}

func validDiscussionSubmissionText(value string, maxBytes int, multiline bool) bool {
	if value == "" || len(value) > maxBytes || !utf8.ValidString(value) {
		return false
	}
	for _, r := range value {
		if unicode.IsControl(r) && !(multiline && (r == '\n' || r == '\t')) {
			return false
		}
	}
	return true
}

func discussionSubmissionHash(parentID uuid.UUID, author, body string) [sha256.Size]byte {
	// Valid names and bodies cannot contain the delimiter.
	payload := make([]byte, 0, len(parentID)+len(author)+1+len(body))
	payload = append(payload, parentID[:]...)
	payload = append(payload, author...)
	payload = append(payload, 0)
	payload = append(payload, body...)
	return sha256.Sum256(payload)
}

func (s *Store) checkDiscussionSubmissionTarget(ctx context.Context, tx *sql.Tx, in DiscussionSubmission) error {
	trashed, err := s.lockDiscussionContent(ctx, tx, in.SiteID, in.ContentID)
	if err != nil {
		return err
	}
	if trashed {
		return ErrNotFound
	}
	var eligible int
	err = tx.QueryRowContext(ctx, s.bind(`SELECT 1
		FROM published_items p JOIN routes r ON r.site_id=p.site_id AND r.host_id=p.host_id AND r.content_id=p.content_id
			AND r.kind='canonical' AND r.normalized_path=p.canonical_path
		JOIN content_types t ON t.site_id=p.site_id AND t.type_id=p.type_id AND t.provisioning_state='active'
		JOIN discussion_policies pol ON pol.site_id=p.site_id AND pol.content_id=p.content_id AND pol.comments_open
		WHERE p.site_id=? AND p.host_id=? AND p.content_id=? AND p.visibility='public'`),
		s.id(in.SiteID), s.id(in.HostID), s.id(in.ContentID)).Scan(&eligible)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	return err
}

func (s *Store) checkDiscussionSubmissionReceipt(ctx context.Context, tx *sql.Tx, in DiscussionSubmission, payload [sha256.Size]byte) (bool, error) {
	var contentID uuid.UUID
	var saved []byte
	err := tx.QueryRowContext(ctx, s.bind(`SELECT content_id,payload_hash FROM discussion_submission_receipts
		WHERE site_id=? AND request_id=?`), s.id(in.SiteID), s.id(in.RequestID)).Scan(&contentID, &saved)
	if err == nil {
		if contentID != in.ContentID || !bytes.Equal(saved, payload[:]) {
			return false, ErrConflict
		}
		return true, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return false, err
	}
	var duplicate int
	err = tx.QueryRowContext(ctx, s.bind(`SELECT 1 FROM discussion_submission_receipts
		WHERE site_id=? AND content_id=? AND payload_hash=?`), s.id(in.SiteID), s.id(in.ContentID), payload[:]).Scan(&duplicate)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err == nil {
		err = ErrDiscussionDuplicate
	}
	return false, err
}

type discussionSubmissionLimits struct {
	windowStart int64
	key, counts []byte
	total       int
	policy      DiscussionRatePolicy
}

// The aggregate lock serializes acceptance and receipt checks across editions
// on the same site. Every caller takes its content lock first.
func (s *Store) lockDiscussionSubmissionLimits(ctx context.Context, tx *sql.Tx, siteID uuid.UUID) (discussionSubmissionLimits, error) {
	var limits discussionSubmissionLimits
	query := s.bind(`SELECT window_start,bucket_key,bucket_counts,total,client_limit,site_limit,policy_version
		FROM discussion_submission_limits WHERE site_id=? FOR UPDATE`)
	args := []any{s.id(siteID)}
	scan := func() error {
		return tx.QueryRowContext(ctx, query, args...).Scan(&limits.windowStart, &limits.key, &limits.counts, &limits.total,
			&limits.policy.ClientLimit, &limits.policy.SiteLimit, &limits.policy.Version)
	}
	err := scan()
	if !errors.Is(err, sql.ErrNoRows) {
		return limits, err
	}
	insert := `INSERT INTO discussion_submission_limits (site_id,window_start,bucket_key,bucket_counts,total)
		VALUES (?,0,?,?,0)`
	if s.engine == PostgreSQL {
		insert += " ON CONFLICT (site_id) DO NOTHING"
	} else {
		insert += " ON DUPLICATE KEY UPDATE site_id=site_id"
	}
	_, err = tx.ExecContext(ctx, s.bind(insert), s.id(siteID), make([]byte, sha256.Size), make([]byte, discussionRateBuckets))
	if err != nil {
		return limits, err
	}
	err = scan()
	return limits, err
}

func (limits *discussionSubmissionLimits) accept(ip netip.Addr, now int64) error {
	if limits.windowStart == 0 || now >= limits.windowStart+discussionRateWindowSeconds {
		limits.windowStart = now
		clear(limits.counts)
		limits.total = 0
		if _, err := rand.Read(limits.key); err != nil {
			return err
		}
	}
	ip = ip.Unmap()
	if ip.Is6() {
		ip = netip.PrefixFrom(ip, 64).Masked().Addr()
	}
	mac := hmac.New(sha256.New, limits.key)
	mac.Write(ip.AsSlice())
	bucket := binary.BigEndian.Uint16(mac.Sum(nil)) % discussionRateBuckets
	if limits.total >= limits.policy.SiteLimit || int(limits.counts[bucket]) >= limits.policy.ClientLimit {
		return &DiscussionRateLimitError{RetryAfter: int(min(discussionRateWindowSeconds, limits.windowStart+discussionRateWindowSeconds-now))}
	}
	limits.total++
	limits.counts[bucket]++
	return nil
}

type DiscussionRatePolicy struct {
	ClientLimit int   `json:"client_limit"`
	SiteLimit   int   `json:"site_limit"`
	Version     int64 `json:"version"`
}

func (s *Store) GetDiscussionRatePolicy(ctx context.Context, siteID uuid.UUID) (DiscussionRatePolicy, error) {
	if siteID == uuid.Nil {
		return DiscussionRatePolicy{}, ErrInvalid
	}
	var policy DiscussionRatePolicy
	err := s.db.QueryRowContext(ctx, s.bind(`SELECT client_limit,site_limit,policy_version
		FROM discussion_submission_limits WHERE site_id=?`), s.id(siteID)).
		Scan(&policy.ClientLimit, &policy.SiteLimit, &policy.Version)
	if errors.Is(err, sql.ErrNoRows) {
		return DiscussionRatePolicy{ClientLimit: discussionRateClientLimit, SiteLimit: discussionRateSiteLimit}, nil
	}
	return policy, err
}

// SetDiscussionRatePolicy applies new limits to the current window and leaves
// the counts in place so an operator change cannot grant a fresh allowance.
func (s *Store) SetDiscussionRatePolicy(ctx context.Context, siteID uuid.UUID, expectedVersion int64, clientLimit, siteLimit int) (DiscussionRatePolicy, error) {
	if siteID == uuid.Nil || expectedVersion < 0 || clientLimit < 1 || clientLimit > 255 || siteLimit < clientLimit || siteLimit > 100000 {
		return DiscussionRatePolicy{}, ErrInvalid
	}
	updated := DiscussionRatePolicy{ClientLimit: clientLimit, SiteLimit: siteLimit, Version: expectedVersion + 1}
	err := s.runWrite(ctx, func(tx *sql.Tx) error {
		var err error
		updated, err = s.setDiscussionRatePolicyTx(ctx, tx, siteID, expectedVersion, clientLimit, siteLimit)
		return err
	})
	if err != nil {
		return DiscussionRatePolicy{}, err
	}
	return updated, nil
}

func (s *Store) setDiscussionRatePolicyTx(ctx context.Context, tx *sql.Tx, siteID uuid.UUID, expectedVersion int64, clientLimit, siteLimit int) (DiscussionRatePolicy, error) {
	updated := DiscussionRatePolicy{ClientLimit: clientLimit, SiteLimit: siteLimit, Version: expectedVersion + 1}

	limits, err := s.lockDiscussionSubmissionLimits(ctx, tx, siteID)
	if err != nil {
		return updated, err
	}
	if limits.policy.Version != expectedVersion {
		return DiscussionRatePolicy{}, ErrConflict
	}
	_, err = tx.ExecContext(ctx, s.bind(`UPDATE discussion_submission_limits SET
			client_limit=?,site_limit=?,policy_version=? WHERE site_id=?`),
		updated.ClientLimit, updated.SiteLimit, updated.Version, s.id(siteID))
	return updated, err
}
