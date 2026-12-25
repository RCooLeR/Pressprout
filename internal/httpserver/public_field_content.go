package httpserver

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"fmt"
	"net/http"
	"net/url"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/storage"
)

type publicFieldContentReader interface {
	ListPublicFieldContent(context.Context, storage.PublicFieldQuery) (storage.PublicFieldPage, error)
}
type publicFieldAPICursor struct {
	Version     int       `json:"v"`
	Scope       string    `json:"s"`
	ID          uuid.UUID `json:"id"`
	PublishedAt time.Time `json:"at"`
	SortValue   *int64    `json:"sort_value"`
	Policy      string    `json:"policy"`
}

func hasPublicFieldQuery(values url.Values) bool {
	if values.Has("sort") {
		return true
	}
	for key := range values {
		if strings.HasPrefix(key, "filter.") {
			return true
		}
	}
	return false
}
func (a *ContentAPI) servePublicFieldContent(ctx context.Context, w http.ResponseWriter, r *http.Request, values url.Values, base storage.PublicContentQuery, limit int, epoch uuid.UUID) {
	if base.Namespace == "" || base.SoftwareRelease != "" || base.TopicID != "" {
		a.problem(w, r, 400)
		return
	}
	query := storage.PublicFieldQuery{Base: base, Sort: values.Get("sort")}
	for key, v := range values {
		if field, ok := strings.CutPrefix(key, "filter."); ok {
			if field == "" {
				a.problem(w, r, 400)
				return
			}
			query.Filters = append(query.Filters, storage.PublicFieldFilter{Key: field, Value: v[0]})
		}
	}
	slices.SortFunc(query.Filters, func(a, b storage.PublicFieldFilter) int { return strings.Compare(a.Key, b.Key) })
	if len(query.Filters) > storage.MaxPublicFieldFilters {
		a.problem(w, r, 400)
		return
	}
	identity, _ := json.Marshal(struct {
		Site, Host, Locale, Namespace, Type, Sort, Epoch string
		Filters                                          []storage.PublicFieldFilter
		Term                                             string `json:",omitempty"`
	}{a.site.String(), a.host.String(), base.Locale, base.Namespace, base.TypeKey, query.Sort, epoch.String(), query.Filters, func() string {
		if base.TermID != uuid.Nil {
			return base.TermID.String()
		}
		return ""
	}()})
	sum := sha256.Sum256(identity)
	scope := fmt.Sprintf("%x", sum)
	if token := values.Get("after"); token != "" {
		var cursor publicFieldAPICursor
		if len(token) > 1024 {
			a.problem(w, r, 400)
			return
		}
		raw, err := base64.RawURLEncoding.Strict().DecodeString(token)
		if err != nil || jsonv2.Unmarshal(raw, &cursor, jsonv2.RejectUnknownMembers(true)) != nil || cursor.Version != 1 || cursor.Scope != scope || len(cursor.Policy) != 64 {
			a.problem(w, r, 400)
			return
		}
		query.After = &storage.PublicFieldCursor{ID: cursor.ID, PublishedAt: cursor.PublishedAt, SortValue: cursor.SortValue, Policy: cursor.Policy}
	}
	reader, ok := a.reader.(publicFieldContentReader)
	if !ok {
		a.problem(w, r, 404)
		return
	}
	page, err := reader.ListPublicFieldContent(ctx, query)
	if err != nil {
		if base.TermID != uuid.Nil {
			a.fenceTermContentError(ctx, w, r, epoch, err, func() error { _, e := reader.ListPublicFieldContent(ctx, query); return e })
			return
		}
		a.failure(w, r, err)
		return
	}
	original := page
	result := struct {
		Items []contentAPIItem `json:"items"`
		Next  string           `json:"next_cursor,omitempty"`
	}{Items: make([]contentAPIItem, 0, min(limit, len(page.Items)))}
	if len(page.Items) > limit {
		page.Items = page.Items[:limit]
		last := page.Items[len(page.Items)-1]
		raw, _ := json.Marshal(publicFieldAPICursor{Version: 1, Scope: scope, ID: last.ContentID, PublishedAt: last.PublishedAt, SortValue: last.SortValue, Policy: page.Policy})
		result.Next = base64.RawURLEncoding.EncodeToString(raw)
	}
	policy, _ := a.addressPolicy(ctx)
	for _, item := range page.Items {
		dto := a.summary(policy, item.PublishedItem, apiType(item.Type.Namespace, item.Type.Key, item.Type.Label))
		dto.Documentation = apiDocumentation(item.Documentation)
		result.Items = append(result.Items, dto)
	}
	if base.TermID != uuid.Nil {
		a.sendTermContent(ctx, w, r, result, base.Locale, epoch, func() (bool, error) {
			latest, e := reader.ListPublicFieldContent(ctx, query)
			return reflect.DeepEqual(original, latest), e
		})
		return
	}
	a.send(w, r, result, base.Locale, epoch)
}
