package diagnostics

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/google/uuid"
)

const maxOutboundHTTP = 4

// AssistantOperation identifies one private Desk action without retaining its
// route, resource identifiers, provider URL or input.
type AssistantOperation string

const (
	AssistantCompose        AssistantOperation = "compose"
	AssistantSuggest        AssistantOperation = "suggest"
	AssistantProposeBlocks  AssistantOperation = "propose_blocks"
	AssistantRecommendMedia AssistantOperation = "recommend_media"
)

type OutboundOperation string
type OutboundOutcome string

const (
	OllamaModelInspection   OutboundOperation = "ollama_model_inspection"
	OllamaInference         OutboundOperation = "ollama_inference"
	OutboundOK              OutboundOutcome   = "ok"
	OutboundHTTPError       OutboundOutcome   = "http_error"
	OutboundTransportError  OutboundOutcome   = "transport_error"
	OutboundInvalidResponse OutboundOutcome   = "invalid_response"
	OutboundTimeout         OutboundOutcome   = "timeout"
	OutboundCanceled        OutboundOutcome   = "canceled"
)

type OutboundHTTP struct {
	Operation  OutboundOperation `json:"operation"`
	Method     string            `json:"method"`
	Status     int               `json:"status,omitempty"`
	Outcome    OutboundOutcome   `json:"outcome"`
	DurationUS int64             `json:"duration_us"`
}

type assistantTraceKey struct{}

// BeginAssistant isolates outbound timing from the ordinary request sampler,
// including SQL and template timing instrumentation.
func (s *Store) BeginAssistant(ctx context.Context, site uuid.UUID, op AssistantOperation) context.Context {
	switch op {
	case AssistantCompose, AssistantSuggest, AssistantProposeBlocks, AssistantRecommendMedia:
	default:
		return ctx
	}
	// Reuse the same bounded store without installing this capture as a SQL
	// or render trace. Fingerprint the fixed action, never an incoming path.
	_, capture := s.Begin(ctx, site, http.MethodPost, "desk.assistant."+string(op))
	if capture == nil {
		return ctx
	}
	capture.trace.AssistantOperation = op
	return context.WithValue(ctx, assistantTraceKey{}, capture)
}

func assistantCapture(ctx context.Context) *Capture {
	c, _ := ctx.Value(assistantTraceKey{}).(*Capture)
	return c
}

// RecordOllamaHTTP records the exchange through bounded body processing and
// response validation, using only application-defined operation and outcome.
func RecordOllamaHTTP(ctx context.Context, op OutboundOperation, status int, outcome OutboundOutcome, started time.Time) {
	c := assistantCapture(ctx)
	if c == nil || (op != OllamaModelInspection && op != OllamaInference) {
		return
	}
	switch outcome {
	case OutboundOK, OutboundHTTPError, OutboundTransportError, OutboundInvalidResponse, OutboundTimeout, OutboundCanceled:
	default:
		return
	}
	if status < 100 || status > 599 {
		status = 0
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.finished && len(c.trace.OutboundHTTP) < maxOutboundHTTP {
		c.trace.OutboundHTTP = append(c.trace.OutboundHTTP, OutboundHTTP{
			Operation: op, Method: http.MethodPost, Status: status, Outcome: outcome, DurationUS: time.Since(started).Microseconds(),
		})
	}
}

// FinishAssistant publishes only traces with a real outbound operation. An
// adapter or validation that returned before sending anything leaves no record.
func (s *Store) FinishAssistant(ctx context.Context, err error) {
	c := assistantCapture(ctx)
	if c == nil {
		return
	}
	c.mu.Lock()
	if c.finished || len(c.trace.OutboundHTTP) == 0 {
		c.mu.Unlock()
		return
	}
	switch {
	case err == nil:
		c.trace.Outcome = "proposed"
	case errors.Is(err, context.DeadlineExceeded):
		c.trace.Outcome = "provider_timeout"
	case errors.Is(err, context.Canceled):
		c.trace.Outcome = "provider_canceled"
	default:
		c.trace.Outcome = "provider_error"
		last := c.trace.OutboundHTTP[len(c.trace.OutboundHTTP)-1]
		if last.Operation == OllamaInference && last.Outcome == OutboundOK {
			c.trace.Outcome = "provider_validation_error"
		}
	}
	c.mu.Unlock()
	s.Finish(c)
}
