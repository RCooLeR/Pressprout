package httpapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/diagnostics"
)

func TestPublicationReceiptIsIndependentOfRequestSampling(t *testing.T) {
	site := uuid.New()
	api := &API{siteID: site, traces: diagnostics.NewStore(3, time.Minute), traceEvery: 2}
	req := httptest.NewRequest(http.MethodPost, "/api/v1/content/"+uuid.NewString()+"/publication", nil)
	for i := range 4 {
		event := uuid.New()
		if i == 3 {
			event = uuid.Nil // The sampled operation committed no publication.
		}
		_, capture := api.beginPublicationTrace(req)
		reply := httptest.NewRecorder()
		api.sendPublication(reply, article{}, capture, event, "content.published", 3)
		var fields map[string]json.RawMessage
		if err := json.Unmarshal(reply.Body.Bytes(), &fields); err != nil {
			t.Fatal(err)
		}
		raw, present := fields["publication_event_id"]
		if present != (event != uuid.Nil) || present && string(raw) != `"`+event.String()+`"` {
			t.Fatal("editorial receipt does not match the committed transaction")
		}
		header := reply.Header().Get("Pressprout-Trace-ID")
		if (header != "") != (i == 1) {
			t.Fatal("only sampled requests with a committed event should expose a private trace")
		}
		if header != "" {
			got, ok := api.traces.Get(site, uuid.MustParse(header))
			if !ok || got.PublicationEventID != event || got.Revision != 3 {
				t.Fatal("the retained sample did not identify this committed event")
			}
		}
	}
	if count := len(api.traces.Latest(site, 10)); count != 1 {
		t.Fatalf("retained %d traces, want 1", count)
	}
}
