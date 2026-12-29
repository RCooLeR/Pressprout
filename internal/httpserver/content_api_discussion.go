package httpserver

import (
	"bytes"
	"context"
	"encoding/base64"
	json "encoding/json/v2"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/builtinmodules"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

type publicDiscussionPageReader interface {
	ReadPublicDiscussion(context.Context, uuid.UUID, uuid.UUID, uuid.UUID, *storage.DiscussionCursor, int) (storage.PublicDiscussionPage, error)
}

type contentAPIDiscussionItem struct {
	ID           uuid.UUID  `json:"id"`
	URL          string     `json:"url"`
	AuthorName   string     `json:"author_name"`
	Body         string     `json:"body"`
	Kind         string     `json:"kind"`
	CreatedAt    time.Time  `json:"created_at"`
	ParentID     *uuid.UUID `json:"parent_id,omitempty"`
	ParentAuthor string     `json:"parent_author,omitempty"`
}

type contentAPIDiscussion struct {
	ContentID    uuid.UUID                  `json:"content_id"`
	Title        string                     `json:"title"`
	Locale       string                     `json:"locale"`
	CanonicalURL string                     `json:"canonical_url"`
	HostedURL    string                     `json:"hosted_url"`
	FeedURL      string                     `json:"feed_url"`
	Open         bool                       `json:"open"`
	Items        []contentAPIDiscussionItem `json:"items"`
	NextCursor   string                     `json:"next_cursor,omitempty"`
}

type publicDiscussionAPICursor struct {
	Version int    `json:"v"`
	Scope   string `json:"scope"`
	At      string `json:"at"`
	ID      string `json:"id"`
}

func parsePublicDiscussionCursor(token, scope string) (*storage.DiscussionCursor, error) {
	if token == "" {
		return nil, nil
	}
	if len(token) > 1024 {
		return nil, storage.ErrInvalid
	}
	raw, err := base64.RawURLEncoding.Strict().DecodeString(token)
	var cursor publicDiscussionAPICursor
	if err != nil || base64.RawURLEncoding.EncodeToString(raw) != token || json.Unmarshal(raw, &cursor, json.RejectUnknownMembers(true)) != nil || cursor.Version != 1 || cursor.Scope != scope {
		return nil, storage.ErrInvalid
	}
	id, valid := canonicalDiscussionID(cursor.ID)
	at, err := time.Parse(time.RFC3339Nano, cursor.At)
	if !valid || err != nil || at.UTC().Format(time.RFC3339Nano) != cursor.At || !(storage.ArchiveCursor{PublishedAt: at, ContentID: id}).Valid() {
		return nil, storage.ErrInvalid
	}
	return &storage.DiscussionCursor{CreatedAt: at, ID: id}, nil
}

func encodePublicDiscussionCursor(next *storage.DiscussionCursor, scope string) string {
	if next == nil {
		return ""
	}
	raw, _ := json.Marshal(publicDiscussionAPICursor{Version: 1, Scope: scope, At: next.CreatedAt.UTC().Format(time.RFC3339Nano), ID: next.ID.String()})
	return base64.RawURLEncoding.EncodeToString(raw)
}

func (a *ContentAPI) readDiscussionProjection(ctx context.Context, id uuid.UUID, after *storage.DiscussionCursor, limit int, scope string) (contentAPIDiscussion, error) {
	reader, ok := a.reader.(publicDiscussionPageReader)
	if !ok {
		return contentAPIDiscussion{}, storage.ErrNotFound
	}
	thread, err := reader.ReadPublicDiscussion(ctx, a.site, a.host, id, after, limit)
	if err != nil {
		return contentAPIDiscussion{}, err
	}
	policy, _ := a.addressPolicy(ctx)
	result := contentAPIDiscussion{ContentID: id, Title: thread.Title, Locale: thread.Locale, CanonicalURL: a.publicURL(policy, thread.Path),
		HostedURL: a.absoluteInGarden(policy, discussionPath(id)), FeedURL: a.absoluteInGarden(policy, discussionPath(id)+discussionFeedSuffix), Open: thread.Open,
		Items: make([]contentAPIDiscussionItem, 0, len(thread.Comments)), NextCursor: encodePublicDiscussionCursor(thread.Next, scope)}
	for _, comment := range thread.Comments {
		item := contentAPIDiscussionItem{ID: comment.ID, URL: a.absoluteInGarden(policy, discussionCommentPath(id, comment.ID)), AuthorName: comment.AuthorName,
			Body: comment.Body, Kind: string(comment.Kind), CreatedAt: comment.CreatedAt.UTC()}
		if comment.ParentID != uuid.Nil {
			parent := comment.ParentID
			item.ParentID, item.ParentAuthor = &parent, comment.ParentAuthor
		}
		result.Items = append(result.Items, item)
	}
	return result, nil
}

func (a *ContentAPI) servePublicDiscussion(ctx context.Context, w http.ResponseWriter, r *http.Request, values url.Values, epoch uuid.UUID) {
	id, valid := canonicalDiscussionID(values.Get("content_id"))
	limit := discussionPageSize
	if values.Has("limit") {
		var err error
		limit, err = strconv.Atoi(values.Get("limit"))
		if err != nil || limit < 1 || limit > 100 || strconv.Itoa(limit) != values.Get("limit") {
			a.problem(w, r, 400)
			return
		}
	}
	if !valid {
		a.problem(w, r, 400)
		return
	}
	scope, err := collectionIdentity([]any{"discussion", a.site, a.host, id, epoch, limit})
	if err != nil {
		a.problem(w, r, 503)
		return
	}
	after, err := parsePublicDiscussionCursor(values.Get("after"), scope)
	if err != nil {
		a.failure(w, r, err)
		return
	}
	first, err := a.readDiscussionProjection(ctx, id, after, limit, scope)
	if err != nil {
		a.failure(w, r, err)
		return
	}
	var body contentAPIBuffer
	if err := json.MarshalWrite(&body, first, json.Deterministic(true)); err != nil {
		a.problem(w, r, 503)
		return
	}
	currentEpoch, err := a.reader.RuntimeEpoch(ctx)
	if err != nil || currentEpoch != epoch {
		a.problem(w, r, 503)
		return
	}
	second, err := a.readDiscussionProjection(ctx, id, after, limit, scope)
	if err != nil {
		a.failure(w, r, err)
		return
	}
	var latest contentAPIBuffer
	if err := json.MarshalWrite(&latest, second, json.Deterministic(true)); err != nil || !bytes.Equal(body.Bytes(), latest.Bytes()) {
		a.problem(w, r, 503)
		return
	}
	currentEpoch, err = a.reader.RuntimeEpoch(ctx)
	if err != nil || currentEpoch != epoch {
		a.problem(w, r, 503)
		return
	}
	if !a.requireModule(ctx, w, r, builtinmodules.Discussion) {
		return
	}
	a.writeScoped(w, r, body.Bytes(), first.Locale, epoch, "discussion/"+scope)
}
