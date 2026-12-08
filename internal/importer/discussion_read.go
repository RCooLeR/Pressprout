package importer

import (
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"strconv"
	"time"

	"github.com/RCooLeR/Pressprout/internal/storage"
)

// WordPressDiscussionArticle contains discussion data for one source article.
// CommentStatus is empty when the export does not specify a policy.
type WordPressDiscussionArticle struct {
	PostID        int64
	CommentStatus string
	Entries       []WordPressDiscussionEntry
}

// WordPressDiscussionEntry contains public source data and moderation state.
// ParentID is zero for a top-level entry. CreatedAt is in UTC.
type WordPressDiscussionEntry struct {
	ID        int64
	ParentID  int64
	Author    string
	Body      string
	Kind      string
	Status    string
	CreatedAt time.Time
}

// WordPressDiscussionError locates a WXR problem without reporting field
// values. Item and Entry are one-based positions when available.
type WordPressDiscussionError struct {
	Code      string
	Field     string
	Item      int
	FirstItem int
	Entry     int
	PostID    int64
	CommentID int64
	ParentID  int64
}

func (e *WordPressDiscussionError) Error() string {
	return fmt.Sprintf("WXR discussion %s (item %d, first item %d, entry %d, post ID %d, comment ID %d, parent ID %d, field %q)",
		e.Code, e.Item, e.FirstItem, e.Entry, e.PostID, e.CommentID, e.ParentID, e.Field)
}

// ReadWordPressDiscussion visits WXR records with a discussion policy or
// entries in document order. The visitor must stage its work until this
// function returns successfully, because later records can invalidate earlier
// ones. A nil visitor validates the export without retaining discussion text.
func ReadWordPressDiscussion(input io.Reader, visit func(WordPressDiscussionArticle) error) error {
	owners := make(map[int64]int)
	var unresolved *WordPressDiscussionError
	var visitErr error
	itemPosition := 0
	err := scanWXRWithOptions(input, nil, func(id int64, item sourceItem) error {
		itemPosition++
		entries := item.Comments.detail.entries
		status := item.discussionStatus
		switch status {
		case "unspecified":
			if len(entries) == 0 {
				return nil
			}
			status = ""
		case "unrecognized":
			return &WordPressDiscussionError{Code: "invalid_field", Field: "comment_status", Item: itemPosition, PostID: id}
		}
		if err := checkWordPressDiscussionLinks(entries, itemPosition, id, owners, &unresolved); err != nil {
			return err
		}
		if visit != nil {
			visitErr = visit(WordPressDiscussionArticle{PostID: id, CommentStatus: status, Entries: entries})
		}
		return visitErr
	}, nil, nil, nil, true)
	if visitErr != nil {
		return visitErr
	}
	var issue *WordPressDiscussionError
	switch {
	case errors.As(err, &issue):
		return issue
	case errors.Is(err, errWXRSizeLimit):
		return &WordPressDiscussionError{Code: "size_limit"}
	case err != nil:
		return &WordPressDiscussionError{Code: "invalid_export"}
	case unresolved != nil:
		if _, exists := owners[unresolved.ParentID]; exists {
			unresolved.Code = "parent_on_different_article"
		}
		return unresolved
	}
	return nil
}

func (s *sourceItem) readDiscussionItem(decoder *xml.Decoder, start xml.StartElement) error {
	wire := struct {
		ID       discussionScalar  `xml:"http://wordpress.org/export/1.2/ post_id"`
		Status   discussionScalar  `xml:"http://wordpress.org/export/1.2/ comment_status"`
		Comments *wxrCommentCounts `xml:"http://wordpress.org/export/1.2/ comment"`
	}{Comments: &s.Comments}
	if err := decoder.DecodeElement(&wire, &start); err != nil {
		return err
	}
	id := wire.ID.numericID()
	if id < 1 {
		return &WordPressDiscussionError{Code: "invalid_field", Field: "post_id"}
	}
	s.ID = strconv.FormatInt(id, 10)
	s.discussionStatus = wire.Status.status()
	return nil
}

func checkWordPressDiscussionLinks(entries []WordPressDiscussionEntry, item int, postID int64, owners map[int64]int, unresolved **WordPressDiscussionError) error {
	if len(entries) == 0 {
		return nil
	}
	issue := func(code string, i int) *WordPressDiscussionError {
		entry := entries[i]
		return &WordPressDiscussionError{Code: code, Item: item, Entry: i + 1, PostID: postID, CommentID: entry.ID, ParentID: entry.ParentID}
	}
	positions := make(map[int64]int, len(entries))
	for i, entry := range entries {
		if first, exists := owners[entry.ID]; exists {
			duplicate := issue("duplicate_comment_id", i)
			duplicate.FirstItem = first
			return duplicate
		}
		owners[entry.ID] = item
		positions[entry.ID] = i
	}
	// Walk each parent chain iteratively to accommodate deep or forward links.
	const (
		unseen = iota
		active
		complete
	)
	states := make([]uint8, len(entries))
	var chain []int
	for i := range entries {
		chain = chain[:0]
		for current := i; states[current] != complete; {
			if states[current] == active {
				return issue("parent_cycle", current)
			}
			states[current] = active
			chain = append(chain, current)
			parentID := entries[current].ParentID
			if parentID == 0 {
				break
			}
			parent, exists := positions[parentID]
			if !exists {
				if *unresolved == nil {
					*unresolved = issue("missing_parent", current)
				}
				break
			}
			current = parent
		}
		for _, visited := range chain {
			states[visited] = complete
		}
	}
	return nil
}

type wxrDiscussionEntries struct {
	entries []WordPressDiscussionEntry
}

func (d *wxrDiscussionEntries) read(decoder *xml.Decoder) error {
	var id, parent, approval, kind, date discussionScalar
	var author, body string
	var sawAuthor, sawBody bool
	issue := func(field string) error {
		return &WordPressDiscussionError{Code: "invalid_field", Field: field, Entry: len(d.entries) + 1}
	}
	for {
		token, err := decoder.Token()
		if err != nil {
			return err
		}
		switch value := token.(type) {
		case xml.EndElement:
			entry := WordPressDiscussionEntry{ID: id.numericID(), ParentID: parent.numericID(), Author: author, Body: body}
			if entry.ID < 1 {
				return issue("comment_id")
			}
			if entry.ParentID < 0 {
				return issue("comment_parent")
			}
			status := approval.approvalBucket()
			if status == len(discussionApproval)-1 {
				return issue("comment_approved")
			}
			entry.Status = discussionApproval[status]
			typ := kind.typeBucket()
			if typ == len(discussionTypes)-1 {
				return issue("comment_type")
			}
			entry.Kind = discussionTypes[typ]
			const layout = "2006-01-02 15:04:05"
			createdAt, err := time.Parse(layout, date.text)
			if date.invalid || err != nil || !storage.ValidDiscussionCreatedAt(createdAt) || createdAt.Format(layout) != date.text {
				return issue("comment_date_gmt")
			}
			entry.CreatedAt = createdAt
			if !sawAuthor || len(author) > storage.MaxDiscussionAuthorBytes {
				return issue("comment_author")
			}
			if !sawBody {
				return issue("comment_content")
			}
			d.entries = append(d.entries, entry)
			return nil
		case xml.Directive:
			return &WordPressDiscussionError{Code: "invalid_export", Entry: len(d.entries) + 1}
		case xml.StartElement:
			var scalar *discussionScalar
			var text *string
			var seen *bool
			switch value.Name.Local {
			case "comment_id":
				scalar = &id
			case "comment_parent":
				scalar = &parent
			case "comment_approved":
				scalar = &approval
			case "comment_type":
				scalar = &kind
			case "comment_date_gmt":
				scalar = &date
			case "comment_author":
				text, seen = &author, &sawAuthor
			case "comment_content":
				text, seen = &body, &sawBody
			}
			if value.Name.Space != wordpressNamespace || (scalar == nil && text == nil) {
				if scalar != nil {
					scalar.foreign = true
				}
				err = decoder.Skip()
			} else if scalar != nil {
				err = scalar.UnmarshalXML(decoder, value)
			} else {
				if *seen {
					return issue(value.Name.Local)
				}
				var nested bool
				*text, nested, err = readWXRScalar(decoder)
				if err == nil && nested {
					return issue(value.Name.Local)
				}
				*seen = true
			}
			if err != nil {
				return err
			}
		}
	}
}
