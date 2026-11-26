package app

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/url"
	"regexp"
	"testing"

	"github.com/google/uuid"
	"pressprout/internal/content"
	"pressprout/internal/forms"
	"pressprout/internal/storage"
)

// Submit through the old public server. Its receipt cannot tell us the
// original locale, even if the operator subsequently changes the same form.
func seedPreviousReleaseContribution(t *testing.T, previous string, engine storage.Engine, credential string,
	host uuid.UUID, session string, run func(string, ...string) []byte, write func(string, any) string) func(string) {
	t.Helper()
	site := demoType.SiteID
	field := storage.FieldDefinition{ID: uuid.New(), Key: "observation", Label: "Observation", Kind: "text", Required: true}
	typ := storage.TypeDefinition{SiteID: site, TypeID: uuid.New(), Namespace: "rehearsal", Key: "observation",
		Label: "Observation", Fields: []storage.FieldDefinition{field}}
	form := storage.FormDefinition{Key: "observations", TypeID: typ.TypeID, Locale: "uk", Title: "Spotted in the garden",
		Enabled: true, FieldIDs: []uuid.UUID{field.ID}}
	run(previous, "migrate", "--type-file", write("observation-type.json", typ))
	saveForm := func(expected string) {
		run(previous, "form", "set", "--site-id", site.String(), "--expected-version", expected, "--file", write("observation-form.json", form))
	}
	saveForm("0")
	const answer = "First frost on the rosemary"
	var receipt uuid.UUID
	if !t.Run("visitor_submits_to_previous_release", func(t *testing.T) {
		request := releaseDesk(t, previous, engine, credential, host, "")
		path := forms.PathPrefix + form.Key
		_, page := request(http.MethodGet, "public.example", path, "", "", "", http.StatusOK)
		match := regexp.MustCompile(`name="submission_id" value="([a-f0-9-]{36})"`).FindSubmatch(page)
		if len(match) != 2 {
			t.Fatal("public form did not issue a receipt identity")
		}
		receipt = uuid.MustParse(string(match[1]))
		payload := url.Values{"submission_id": {receipt.String()}, "version": {"1"}, field.ID.String(): {answer}}
		_, page = request(http.MethodPost, "public.example", path, payload.Encode(), "", "", http.StatusOK)
		if !bytes.Contains(page, []byte("<code>"+receipt.String()+"</code>")) {
			t.Fatal("previous release did not acknowledge the submission")
		}
	}) {
		t.FailNow()
	}
	form.Locale = "en"
	saveForm("1")
	return func(candidate string) {
		if !t.Run("review_and_promote_legacy_receipt", func(t *testing.T) {
			request := releaseDesk(t, candidate, engine, credential, host, session)
			path := "/api/v1/form-submissions/" + form.Key + "/" + receipt.String()
			_, raw := request(http.MethodGet, "desk.example", path, "", "", "", http.StatusOK)
			var detail struct {
				Locale string                          `json:"locale"`
				Fields []struct{ Label, Value string } `json:"fields"`
			}
			if err := json.Unmarshal(raw, &detail); err != nil || detail.Locale != "" || len(detail.Fields) != 1 ||
				detail.Fields[0].Label != field.Label || detail.Fields[0].Value != answer {
				t.Fatal("legacy receipt lost its historic field or acquired the current form locale")
			}
			const implicit = `{"title":"First frost","slug":"first-frost"}`
			const explicit = `{"title":"First frost","slug":"first-frost","locale":"uk"}`
			request(http.MethodPost, "desk.example", path+"/draft", implicit, "", "", http.StatusUnprocessableEntity)
			var id uuid.UUID
			for _, status := range []int{http.StatusCreated, http.StatusOK} {
				_, raw = request(http.MethodPost, "desk.example", path+"/draft", explicit, "", "", status)
				var linked struct {
					ContentID uuid.UUID `json:"content_id"`
				}
				if err := json.Unmarshal(raw, &linked); err != nil || linked.ContentID == uuid.Nil || (id != uuid.Nil && linked.ContentID != id) {
					t.Fatal("retry lost the original receipt-to-draft link")
				}
				id = linked.ContentID
			}
			_, raw = request(http.MethodGet, "desk.example", "/api/v1/content/"+id.String(), "", "", "", http.StatusOK)
			var article struct {
				storage.ContentStatus
				Body   json.RawMessage      `json:"body"`
				Values []storage.FieldValue `json:"values"`
			}
			if err := json.Unmarshal(raw, &article); err != nil || article.TypeID != typ.TypeID || article.Locale != "uk" ||
				article.DraftRevision != 1 || article.PublishedRevision != nil || len(article.Values) != 1 ||
				article.Values[0].FieldID != field.ID || article.Values[0].Text == nil || *article.Values[0].Text != answer {
				t.Fatal("promoted draft changed the answer, destination or public state")
			}
			if blocks, native, err := content.ParseBlocks(article.Body); err != nil || !native || len(blocks) != 0 {
				t.Fatal("promoted legacy submission cannot open directly in the native block editor")
			}
		}) {
			t.FailNow()
		}
	}
}
