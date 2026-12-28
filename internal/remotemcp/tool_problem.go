package remotemcp

import (
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"errors"
	"fmt"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/RCooLeR/Pressprout/internal/storage"
)

// Keep text for older clients. Structured fields let clients recover without
// parsing the text or replaying a write whose outcome is unknown.
type toolProblem struct {
	Code     string `json:"code"`
	Message  string `json:"message"`
	Field    string `json:"field,omitempty"`
	Retry    string `json:"retry"`
	ETag     string `json:"etag,omitempty"`
	Conflict bool   `json:"conflict,omitempty"`
}

func (p toolProblem) Error() string { return p.Message }

func (p toolProblem) result() *mcp.CallToolResult {
	text := p.Message
	if p.Conflict {
		data, _ := json.Marshal(p)
		text = string(data)
	}
	out := toolFailure(text)
	out.StructuredContent = p
	return out
}

func inputProblem(field, message string) *toolProblem {
	return &toolProblem{Code: "invalid_input", Field: field, Message: message, Retry: "correct_input"}
}

// refusedInput gives the reason that storage knows, or else general advice.
func refusedInput(err error, general string) *toolProblem {
	if reason := storage.RefusalReason(err); reason != "" {
		return inputProblem("", reason)
	}
	return inputProblem("", general)
}

// knownReason says why storage refused, when the reason is meant for the caller:
// a field, a missing capability, or what stands in the way.
func knownReason(err error) *toolProblem {
	if field, ok := errors.AsType[*storage.FieldValidationError](err); ok {
		return inputProblem("/"+field.FieldKey, field.Reason)
	}
	if missing, ok := errors.AsType[*storage.CapabilityError](err); ok {
		return &toolProblem{Code: "forbidden", Retry: "ask_a_person", Message: missing.Error() + "."}
	}
	if reason := storage.RefusalReason(err); reason != "" {
		return inputProblem("", reason)
	}
	return nil
}

func jsonDecodeProblem(err error, fallback string) *toolProblem {
	if detail, ok := errors.AsType[*jsonv2.SemanticError](err); ok && detail.JSONPointer != "" {
		field := string(detail.JSONPointer)
		return inputProblem(field, fmt.Sprintf("Invalid field %q. Check its name and type against the tool schema.", field))
	}
	return inputProblem("", fallback)
}

func articleDecodeProblem(err error) *toolProblem {
	return jsonDecodeProblem(err, "Provide a valid article edit as a JSON object.")
}

func staleDraft(etag string) *mcp.CallToolResult {
	return toolProblem{Code: "stale_version", Field: "/if_match", Conflict: true, ETag: etag, Retry: "read_before_edit", Message: "The article changed. Read it again and reapply your edits before saving."}.result()
}

func unknownSave() *mcp.CallToolResult {
	return toolProblem{Code: "unknown_outcome", Retry: "verify_before_retry", Message: "The save may have completed. Read the article and verify the change before saving again."}.result()
}

// Called only after an operation's own parser has rejected the arguments.
func invalidArguments(raw []byte, fields map[string]any, required []string, message string) *mcp.CallToolResult {
	var args map[string]json.RawMessage
	if json.Unmarshal(raw, &args) == nil {
		for _, key := range required {
			if args[key] == nil {
				return inputProblem("/"+key, "Missing required field "+key+".").result()
			}
		}
		for key := range args {
			if _, ok := fields[key]; !ok {
				return inputProblem("/"+strings.NewReplacer("~", "~0", "/", "~1").Replace(key), fmt.Sprintf("Unknown field %q.", key)).result()
			}
		}
	}
	return inputProblem("", message).result()
}
