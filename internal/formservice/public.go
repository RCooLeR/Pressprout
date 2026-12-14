package formservice

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

const PublicFieldBytes = 16384

// RecaptchaField is the submitted field that carries a reCAPTCHA token. It is the name the
// widget gives its own hidden field, so a native form posts it without extra script.
const RecaptchaField = "g-recaptcha-response"

// PublicStore carries the anonymous form's declared authority, independently
// of private submission review and editorial credentials.
type PublicStore interface {
	PublicForm(context.Context, uuid.UUID, string) (storage.PublicForm, error)
	SubmitForm(context.Context, uuid.UUID, string, int64, uuid.UUID, map[uuid.UUID]string) (storage.FormReceipt, error)
}

type PublicOption struct {
	Value    string `json:"value"`
	Label    string `json:"label"`
	Selected bool   `json:"-"`
}

// PublicControl is the native control projection. Editorial defaults,
// permissions and delivery configuration never enter its wire representation.
type PublicControl struct {
	Name           string         `json:"id"`
	Key            string         `json:"key"`
	Label          string         `json:"label"`
	Kind           string         `json:"kind"`
	Required       bool           `json:"required"`
	Conditional    bool           `json:"conditional"`
	Multiple       bool           `json:"multiple"`
	Limit          int            `json:"-"`
	MaxBytes       int            `json:"max_bytes"`
	MaxLength      int            `json:"max_length,omitzero"`
	Options        []PublicOption `json:"options"`
	Value          string         `json:"-"`
	HasEmptyChoice bool           `json:"-"`
	HasSelection   bool           `json:"-"`
}

type PublicDefinition struct {
	Key       string          `json:"key"`
	Title     string          `json:"title"`
	Locale    string          `json:"locale"`
	Version   string          `json:"version"`
	HostedURL string          `json:"hosted_url"`
	SubmitURL string          `json:"submit_url"`
	Fields    []PublicControl `json:"fields"`
	// Recaptcha is present while the site requires a reCAPTCHA token with each submission.
	Recaptcha *PublicRecaptcha `json:"recaptcha,omitempty"`
}

// PublicRecaptcha names the Google reCAPTCHA v2 checkbox key and the field that carries
// the visitor's token. The secret key never leaves the server.
type PublicRecaptcha struct {
	SiteKey string `json:"site_key"`
	Field   string `json:"field"`
}

func HasEmptyChoice(choices storage.FieldChoices) bool {
	options, _ := choices.Options()
	for _, option := range options {
		if option.Value == "" {
			return true
		}
	}
	return false
}

func PublicControls(form storage.PublicForm, values map[uuid.UUID]string) []PublicControl {
	controls := make([]PublicControl, 0, len(form.Fields))
	for _, field := range form.Fields {
		label := field.Label
		if label == "" {
			label = strings.TrimSpace(strings.NewReplacer("_", " ", "-", " ").Replace(field.Key))
			if r, size := utf8.DecodeRuneInString(label); size != 0 {
				label = string(unicode.ToUpper(r)) + label[size:]
			}
		}
		limit := PublicFieldBytes
		if field.MaxLength > 0 {
			limit = min(limit, field.MaxLength)
		}
		value, present := values[field.ID]
		control := PublicControl{Name: field.ID.String(), Key: field.Key, Label: label, Kind: field.Kind, Value: value,
			Required: field.Required && field.Conditions == "", Conditional: field.Required && field.Conditions != "",
			Multiple: field.ChoiceList, Limit: limit, MaxBytes: PublicFieldBytes, Options: []PublicOption{}}
		if field.Kind == "text" || field.Kind == "json" {
			control.MaxLength = field.MaxLength
		}
		if field.TextEditor == "color" {
			control.Kind = "color"
		}
		options, _ := field.Choices.Options()
		selected := map[string]bool{}
		if field.ChoiceList && present {
			// FieldChoices uses the same ordered string tokens as submitted lists.
			var tokens []string
			if json.Unmarshal([]byte(value), &tokens) == nil {
				for _, token := range tokens {
					selected[token] = true
				}
			}
		} else if present {
			selected[value] = true
		}
		for _, choice := range options {
			control.HasEmptyChoice = control.HasEmptyChoice || choice.Value == ""
			control.HasSelection = control.HasSelection || selected[choice.Value]
			control.Options = append(control.Options, PublicOption{Value: choice.Value, Label: choice.Label, Selected: selected[choice.Value]})
		}
		controls = append(controls, control)
	}
	return controls
}

// Definition projects an enabled form for other frontends. A non-empty recaptchaSiteKey
// means every submission needs a reCAPTCHA token.
func Definition(form storage.PublicForm, hostedURL, recaptchaSiteKey string) PublicDefinition {
	definition := PublicDefinition{Key: form.Key, Title: form.Title, Locale: form.Locale, Version: strconv.FormatInt(form.Version, 10),
		HostedURL: hostedURL, SubmitURL: hostedURL, Fields: PublicControls(form, nil)}
	if recaptchaSiteKey != "" {
		definition.Recaptcha = &PublicRecaptcha{SiteKey: recaptchaSiteKey, Field: RecaptchaField}
	}
	return definition
}

var ErrUnexpectedPublicField = errors.New("unexpected public form field")

// SubmitPublic retains native empty-control normalization before the storage
// transaction rechecks the enabled form, pinned version, values and receipt.
func SubmitPublic(ctx context.Context, store PublicStore, site uuid.UUID, key string, form storage.PublicForm, version int64, id uuid.UUID,
	fields map[uuid.UUID]string, lists map[uuid.UUID]bool) (storage.FormReceipt, error) {
	if version != form.Version {
		return storage.FormReceipt{}, storage.ErrConflict
	}
	input := maps.Clone(fields)
	matched := 0
	for _, field := range form.Fields {
		if value, ok := input[field.ID]; ok && lists[field.ID] == field.ChoiceList {
			matched++
			if value == "" && !HasEmptyChoice(field.Choices) {
				delete(input, field.ID)
			}
		}
	}
	if matched != len(fields) {
		return storage.FormReceipt{}, ErrUnexpectedPublicField
	}
	return store.SubmitForm(ctx, site, key, version, id, input)
}
