package httpapi

import (
	"encoding/csv"
	"encoding/json"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/formservice"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func TestFormSubmissionExportColumns(t *testing.T) {
	name, note, amount := uuid.New(), uuid.New(), uuid.New()
	text := func(field uuid.UUID, value string) storage.FieldValue {
		return storage.FieldValue{FieldID: field, Kind: "text", Text: &value}
	}
	receipt := func(version int64, labels map[uuid.UUID]string, values ...storage.FieldValue) storage.FormReceiptDetail {
		detail := storage.FormReceiptDetail{Values: values}
		detail.SchemaVersion = version
		for id, label := range labels {
			detail.Fields = append(detail.Fields, storage.FieldDefinition{ID: id, Key: "key", Label: label})
		}
		return detail
	}
	less := int64(-5)
	var columns formExportFields
	first := columns.row(receipt(2, map[uuid.UUID]string{name: "Name", note: "=Name"}, text(name, "=1+1"), text(note, "one"), text(note, "@two")))
	older := columns.row(receipt(1, map[uuid.UUID]string{name: "Old name", amount: "locale"}, text(name, "Ann"),
		storage.FieldValue{FieldID: amount, Kind: "integer", Integer: &less}))
	if want := map[int]string{0: "'=1+1", 1: "one\n'@two"}; len(first.Fields) != 2 || first.Fields[0] != want[0] || first.Fields[1] != want[1] {
		t.Errorf("first row = %v", first.Fields)
	}
	if len(older.Fields) != 2 || older.Fields[0] != "Ann" || older.Fields[2] != "-5" {
		t.Errorf("older row = %v", older.Fields)
	}
	if want := append(slices.Clone(formExportColumns), "Name", "'=Name", "locale (2)"); !slices.Equal(columns.header(), want) {
		t.Errorf("header = %q, want %q", columns.header(), want)
	}
}

func TestFormSubmissionExportContract(t *testing.T) {
	store := editorialAITestStore(t)
	ctx := t.Context()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	site, typ, count, note := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	must(store.ProvisionType(ctx, storage.TypeDefinition{SiteID: site, TypeID: typ, Namespace: "forms", Key: "trail", Label: "Trail",
		Fields: []storage.FieldDefinition{{ID: count, Key: "count", Label: "Bird count", Kind: "integer", Required: true}, {ID: note, Key: "note", Label: "Note", Kind: "text"}}}))
	for key, locale := range map[string]string{"a-trail": "en", "b-trail": "fr"} {
		_, err := store.SaveForm(ctx, site, 0, storage.FormDefinition{Key: key, Title: key, Locale: locale, TypeID: typ, Enabled: true, FieldIDs: []uuid.UUID{count, note}})
		must(err)
	}
	// One more than a page of the export in the first form.
	for i := range formExportPage + 2 {
		key := "a-trail"
		if i > formExportPage {
			key = "b-trail"
		}
		_, err := store.SubmitForm(ctx, site, key, 1, uuid.New(), map[uuid.UUID]string{count: "9007199254740993", note: "=HYPERLINK(1)"})
		must(err)
	}
	identity := access.New(store)
	password := uuid.NewString()
	account := func(username string, role access.Role, locale string) string {
		t.Helper()
		_, err := identity.CreateUser(ctx, site, username, password, role, locale, role == access.Admin)
		must(err)
		session, err := identity.SignIn(ctx, site, username, password)
		must(err)
		return session.Token
	}
	operator := account("operator", access.Admin, "")
	const role = "custom:reviewer"
	_, err := store.SetSiteRole(ctx, site, role, "Reviewer", []string{"forms"}, 0)
	must(err)
	reviewer, translator := account("reviewer", role, "fr"), account("translator", access.Translator, "fr")
	origin, _ := url.Parse("https://desk.example")
	api, err := New(Config{SiteID: site, HostID: uuid.New(), Store: store, AdminOrigin: origin, PublicOrigin: origin})
	must(err)
	request := editorialAIRequest(t, &api, origin)
	const export = formSubmissionsPath + ".csv"
	listed := func(token string, query url.Values) []string {
		t.Helper()
		ids := []string{}
		query.Set("limit", "40")
		for {
			var page formservice.Page
			must(json.Unmarshal(request(http.MethodGet, formSubmissionsPath+"?"+query.Encode(), token, "", nil, http.StatusOK).Body.Bytes(), &page))
			for _, item := range page.Items {
				ids = append(ids, item.SubmissionID.String())
			}
			if page.NextCursor == "" {
				return ids
			}
			query.Set("after", page.NextCursor)
		}
	}
	yesterday, tomorrow := time.Now().UTC().AddDate(0, 0, -1).Format(time.DateOnly), time.Now().UTC().AddDate(0, 0, 2).Format(time.DateOnly)
	for _, tc := range []struct {
		name, token, query string
		rows               int
	}{
		{"everything", operator, "", formExportPage + 2},
		{"one form over two pages", operator, "form_key=a-trail", formExportPage + 1},
		{"a period", operator, "form_key=b-trail&start=" + yesterday + "&end=" + tomorrow, 1},
		{"an empty period", operator, "start=" + tomorrow, 0},
		{"the reviewer's language", reviewer, "", 1},
		{"a form in another language", reviewer, "form_key=a-trail", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			response := request(http.MethodGet, export+"?"+tc.query, tc.token, "", nil, http.StatusOK)
			if response.Header().Get("Content-Type") != "text/csv; charset=utf-8" || response.Header().Get("Cross-Origin-Resource-Policy") != "same-origin" ||
				response.Header().Get("Content-Disposition") != `attachment; filename="pressprout-form-submissions.csv"` {
				t.Fatalf("export headers = %v", response.Header())
			}
			rows, err := csv.NewReader(response.Body).ReadAll()
			must(err)
			header := formExportColumns
			if tc.rows > 0 {
				header = append(slices.Clone(header), "Bird count", "Note")
			}
			if !slices.Equal(rows[0], header) {
				t.Fatalf("header = %q", rows[0])
			}
			exported := []string{}
			for _, row := range rows[1:] {
				exported = append(exported, row[1])
				if row[5] != "9007199254740993" || row[6] != "'=HYPERLINK(1)" {
					t.Fatalf("row = %q", row)
				}
			}
			query, err := url.ParseQuery(tc.query)
			must(err)
			if ids := listed(tc.token, query); len(exported) != tc.rows || !slices.Equal(exported, ids) {
				t.Fatalf("exported %d of %d listed submissions, want %d", len(exported), len(ids), tc.rows)
			}
		})
	}
	for _, query := range []string{"?limit=1", "?after=x", "?form_key=", "?form_key=A", "?start=2026-13-01", "?start=2026-10-02&end=2026-10-02", "?start=2026-10-01&start=2026-10-02"} {
		request(http.MethodGet, export+query, operator, "", nil, http.StatusBadRequest)
	}
	request(http.MethodGet, export, "", "", nil, http.StatusUnauthorized)
	request(http.MethodGet, export, translator, "", nil, http.StatusForbidden)

	api.formSubmissionExport.Store(true)
	if busy := request(http.MethodGet, export, operator, "", nil, http.StatusServiceUnavailable); !strings.Contains(busy.Body.String(), "export-busy") {
		t.Fatal(busy.Body.String())
	}
	api.formSubmissionExport.Store(false)
	must(store.ChangeSiteUserGrant(ctx, site, "reviewer", storage.UserGrant{Role: "translator", Locale: "fr"}))
	request(http.MethodGet, export, reviewer, "", nil, http.StatusUnauthorized)
}
