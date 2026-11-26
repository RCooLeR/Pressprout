package storage

import (
	"bytes"
	"context"
	"errors"

	"github.com/google/uuid"
)

// A dangling or mismatched submission receipt can acknowledge a retry for
// the wrong comment. Check the exact original input while the restore is
// still offline. Moderation may change status but preserves these fields.
func (s *Store) verifyVisitorDiscussion(ctx context.Context) error {
	rows, err := s.db.QueryContext(ctx, `SELECT r.payload_hash,d.comment_id,d.parent_id,COALESCE(d.author_name,''),COALESCE(d.body,''),
		COALESCE(d.source_key IS NULL AND d.kind='comment',false) FROM discussion_submission_receipts r
		LEFT JOIN discussion_comments d ON d.site_id=r.site_id AND d.content_id=r.content_id AND d.comment_id=r.comment_id`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var payload []byte
		var id, parent uuid.NullUUID
		var author, body string
		var native bool
		if err := rows.Scan(&payload, &id, &parent, &author, &body, &native); err != nil {
			return err
		}
		expected := discussionSubmissionHash(parent.UUID, author, body)
		if !id.Valid || !native || !bytes.Equal(payload, expected[:]) {
			return errors.New("invalid visitor discussion receipt")
		}
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return err
	}
	return s.verifyDiscussionRateCounts(ctx)
}

// A policy edit can lower a limit below current usage. Only compare the sum
// with the accepted count for the window, independent of the configured cap.
func (s *Store) verifyDiscussionRateCounts(ctx context.Context) error {
	rows, err := s.db.QueryContext(ctx, "SELECT window_start,bucket_counts,total FROM discussion_submission_limits")
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var start int64
		var counts []byte
		var total int
		if err := rows.Scan(&start, &counts, &total); err != nil {
			return err
		}
		sum := 0
		for _, n := range counts {
			sum += int(n)
		}
		if len(counts) != discussionRateBuckets || sum != total || start < 0 || (start == 0 && total != 0) {
			return errors.New("invalid visitor discussion rate counters")
		}
	}
	return rows.Err()
}
