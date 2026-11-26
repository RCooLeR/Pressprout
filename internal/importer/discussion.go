package importer

import (
	"encoding/xml"
	"errors"
	"strconv"
	"strings"
)

// WordPressDiscussionInventory records aggregate WXR discussion metadata.
// A reply indicates a positive parent reference, not that its target exists.
type WordPressDiscussionInventory struct {
	Comments          int            `json:"comments"`
	ItemsWithComments int            `json:"items_with_comments"`
	Approval          map[string]int `json:"approval"`
	Types             map[string]int `json:"types"`
	Parents           map[string]int `json:"parents"`
	CommentStatus     map[string]int `json:"comment_status"`
}

var discussionApproval = [...]string{"approved", "pending", "trash", "spam", "post_trashed", "ambiguous"}
var discussionTypes = [...]string{"comment", "pingback", "trackback", "other"}
var discussionParents = [...]string{"root", "reply", "invalid"}

type wxrCommentCounts struct {
	total    int
	approval [len(discussionApproval)]int
	types    [len(discussionTypes)]int
	parents  [len(discussionParents)]int
	detail   *wxrDiscussionEntries
}

func (d *WordPressDiscussionInventory) record(comments wxrCommentCounts, status string) {
	if d.CommentStatus == nil {
		d.Approval = make(map[string]int)
		d.Types = make(map[string]int)
		d.Parents = make(map[string]int)
		d.CommentStatus = make(map[string]int)
	}
	d.CommentStatus[status]++
	if comments.total == 0 {
		return
	}
	d.Comments += comments.total
	d.ItemsWithComments++
	mergeDiscussionCounts(d.Approval, discussionApproval[:], comments.approval[:])
	mergeDiscussionCounts(d.Types, discussionTypes[:], comments.types[:])
	mergeDiscussionCounts(d.Parents, discussionParents[:], comments.parents[:])
}

func mergeDiscussionCounts(report map[string]int, buckets []string, counts []int) {
	for i, count := range counts {
		if count > 0 {
			report[buckets[i]] += count
		}
	}
}

func (c *wxrCommentCounts) UnmarshalXML(decoder *xml.Decoder, _ xml.StartElement) error {
	if c.detail != nil {
		return c.detail.read(decoder)
	}
	var approval, kind, parent, id discussionScalar
	for {
		token, err := decoder.Token()
		if err != nil {
			return err
		}
		switch element := token.(type) {
		case xml.EndElement:
			c.total++
			c.approval[approval.approvalBucket()]++
			c.types[kind.typeBucket()]++
			c.parents[parent.parentBucket(id)]++
			return nil
		case xml.Directive:
			return errors.New("WXR directives and document types are unsupported")
		case xml.StartElement:
			var field *discussionScalar
			switch element.Name.Local {
			case "comment_approved":
				field = &approval
			case "comment_type":
				field = &kind
			case "comment_parent":
				field = &parent
			case "comment_id":
				field = &id
			}
			if field == nil || element.Name.Space != wordpressNamespace {
				if field != nil {
					field.foreign = true
				}
				if err := decoder.Skip(); err != nil {
					return err
				}
				continue
			}
			if err := field.UnmarshalXML(decoder, element); err != nil {
				return err
			}
		}
	}
}

// Discussion fields need only a small scalar. Discard oversized values, text
// outside the selected fields, and the content of any nested element.
type discussionScalar struct {
	text                   string
	seen, invalid, foreign bool
}

func (s *discussionScalar) UnmarshalXML(decoder *xml.Decoder, _ xml.StartElement) error {
	if s.seen {
		s.invalid = true
		s.text = ""
		return decoder.Skip()
	}
	s.seen = true
	var data [32]byte
	size := 0
	for {
		token, err := decoder.Token()
		if err != nil {
			return err
		}
		switch value := token.(type) {
		case xml.EndElement:
			if !s.invalid {
				s.text = strings.TrimSpace(string(data[:size]))
			}
			return nil
		case xml.CharData:
			if len(value) > len(data)-size {
				s.invalid = true
			}
			if !s.invalid {
				size += copy(data[size:], value)
			}
		case xml.Directive:
			return errors.New("WXR directives and document types are unsupported")
		case xml.StartElement:
			s.invalid = true
			if err := decoder.Skip(); err != nil {
				return err
			}
		}
	}
}

func (s discussionScalar) status() string {
	switch {
	case !s.seen:
		return "unspecified"
	case !s.invalid && (s.text == "open" || s.text == "closed"):
		return s.text
	default:
		return "unrecognized"
	}
}

func (s discussionScalar) approvalBucket() int {
	if !s.invalid {
		switch s.text {
		case "1":
			return 0
		case "0":
			return 1
		case "trash":
			return 2
		case "spam":
			return 3
		case "post-trashed":
			return 4
		}
	}
	return 5
}

func (s discussionScalar) typeBucket() int {
	if !s.invalid {
		switch s.text {
		case "":
			if s.seen || !s.foreign {
				return 0
			}
		case "comment":
			return 0
		case "pingback":
			return 1
		case "trackback":
			return 2
		}
	}
	return 3
}

func (s discussionScalar) numericID() int64 {
	if s.invalid || s.text == "" || s.text[0] < '0' || s.text[0] > '9' {
		return -1
	}
	id, err := strconv.ParseInt(s.text, 10, 64)
	if err != nil {
		return -1
	}
	return id
}

func (s discussionScalar) parentBucket(commentID discussionScalar) int {
	id := s.numericID()
	switch {
	case id == 0:
		return 0
	case id > 0 && id != commentID.numericID():
		return 1
	default:
		return 2
	}
}
