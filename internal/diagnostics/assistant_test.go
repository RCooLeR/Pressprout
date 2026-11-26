package diagnostics

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestAssistantTraceOnlyStoresBoundedFixedHTTPMetadata(t *testing.T) {
	site := uuid.New()
	store := NewStore(2, time.Minute)
	ctx := store.BeginAssistant(t.Context(), site, AssistantSuggest)
	SQL(ctx, "sql_in_assistant", "SELECT secret FROM no", time.Now())
	RecordOllamaHTTP(ctx, "provider-address", 200, OutboundOK, time.Now())
	RecordOllamaHTTP(ctx, OllamaInference, 200, "raw error", time.Now())
	store.FinishAssistant(ctx, context.Canceled)
	if len(store.Latest(site, 5)) != 0 {
		t.Fatal("trace retained an empty or unrecognized provider diagnostic")
	}
	ctx = store.BeginAssistant(t.Context(), site, AssistantSuggest)
	for range 9 {
		RecordOllamaHTTP(ctx, OllamaInference, 999, OutboundCanceled, time.Now())
	}
	store.FinishAssistant(ctx, context.Canceled)
	saved := store.Latest(site, 1)[0]
	if saved.Outcome != "provider_canceled" || saved.OutboundHTTP[0].Status != 0 ||
		saved.SQLCalls != 0 || len(saved.OutboundHTTP) != maxOutboundHTTP {
		t.Fatal("assistant trace lost fixed fields or boundedness")
	}
	saved.OutboundHTTP[0].Outcome = OutboundOK
	retained, ok := store.Get(site, saved.ID)
	if !ok || retained.OutboundHTTP[0].Outcome != OutboundCanceled {
		t.Fatal("consumer could mutate the retained outbound timeline")
	}
}
