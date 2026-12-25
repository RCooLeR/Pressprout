package remotemcp

import (
	"errors"
	"github.com/RCooLeR/Pressprout/internal/editorialservice"
	"github.com/RCooLeR/Pressprout/internal/machineops"
	"github.com/RCooLeR/Pressprout/internal/storage"
	"strings"
	"testing"
)

func TestDraftCreationToolArguments(t *testing.T) {
	valid := `{"type_id":"10000000-0000-4000-8000-000000000001","locale":"en","title":"Draft","body":[],"layout_key":null}`
	if _, err := parseDraftCreation([]byte(valid)); err != nil {
		t.Fatal(err)
	}
	for _, raw := range []string{`null`, `[]`, `{"locale":"en","locale":"uk"}`, `{"site_id":"x"}`, `{"content_id":"x"}`, `{"owner_id":"x"}`, `{"editor_id":"x"}`, `{"translation_group_id":"x"}`, `{"published":true}`, `{"admin_email":null}`, strings.Repeat(" ", editorialservice.CreateBodyLimit) + valid} {
		if _, err := parseDraftCreation([]byte(raw)); err == nil {
			t.Fatal("invalid creation accepted", raw[:min(len(raw), 128)])
		}
	}
}

func TestDraftCreationUnknownOutcomePrecedesWrappedValidation(t *testing.T) {
	unknown := errors.Join(storage.ErrWriteOutcomeUnknown, storage.ErrInvalid)
	if !strings.Contains(draftCreationErrorMessage(unknown), "may have completed") {
		t.Fatal("uncertain rollback was reported as safe validation failure")
	}
	if strings.Contains(draftCreationErrorMessage(storage.ErrInvalid), "may have completed") {
		t.Fatal("known validation failure lost its meaning")
	}
}

func TestDraftCreationMixedRequestLimit(t *testing.T) {
	mixed, err := machineops.New([]string{"createDraft", "saveNavigationMenu"})
	if err != nil {
		t.Fatal(err)
	}
	if maxSiteRequest(mixed) != editorialservice.CreateBodyLimit+(64<<10) {
		t.Fatal("mixed grant lost native draft size")
	}
}

// Each refusal names what to check, so an agent can correct its call.
func TestDraftCreationErrorsNameTheField(t *testing.T) {
	for err, want := range map[error]string{
		editorialservice.ErrInvalidLayout:      "layout_key",
		storage.ErrArticleReferenceUnavailable: "article",
		storage.ErrMediaReferenceUnavailable:   "featured_image_version_id",
		storage.ErrForbidden:                   "type_id",
		storage.ErrNotFound:                    "type_id",
		storage.ErrInvalid:                     "body",
		&storage.FieldValidationError{FieldKey: "cta_link", Reason: "json_value must be a link object"}: "cta_link",
	} {
		if got := draftCreationErrorMessage(err); !strings.Contains(got, want) {
			t.Errorf("%v: %q names no %s", err, got, want)
		}
	}
}

func TestDraftCreationDecodeErrorNamesPointer(t *testing.T) {
	_, err := parseDraftCreation([]byte(`{"type_id":"10000000-0000-4000-8000-000000000001","locale":"en","titel":"typo"}`))
	if err == nil {
		t.Fatal("expected unknown field error")
	}
	problem := jsonDecodeProblem(err, "Invalid draft creation arguments.")
	if problem.Field != "/titel" || !strings.Contains(problem.Message, "/titel") {
		t.Fatalf("expected /titel pointer, got %+v", problem)
	}
	_, err = parseDraftCreation([]byte(`{"type_id":"10000000-0000-4000-8000-000000000001","locale":"en","values":[{"bad_key":1}]}`))
	if err == nil {
		t.Fatal("expected nested unknown field error")
	}
	problem = jsonDecodeProblem(err, "Invalid draft creation arguments.")
	if problem.Field != "/values/0/bad_key" {
		t.Fatalf("expected /values/0/bad_key pointer, got %+v", problem)
	}
}
