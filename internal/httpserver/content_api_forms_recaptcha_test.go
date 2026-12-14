package httpserver

import (
	"context"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/RCooLeR/Pressprout/internal/storage"
	"github.com/google/uuid"
)

type protectedFormAPIFixture struct {
	publicFormAPIFixture
	settings storage.RecaptchaSettings
	err      error
}

func (f *protectedFormAPIFixture) ReadRecaptchaSettings(context.Context, uuid.UUID) (storage.RecaptchaSettings, error) {
	return f.settings, f.err
}

func TestContentAPIFormDefinitionNamesKeysAndRecaptcha(t *testing.T) {
	fixture := &protectedFormAPIFixture{publicFormAPIFixture: publicFormAPIFixture{form: storage.PublicForm{Key: "contact", Title: "Contact", Locale: "uk", Version: 3,
		Fields: []storage.FieldDefinition{{ID: uuid.New(), Key: "email", Kind: "text", Label: "Email", Required: true}}}}}
	api, err := NewContentAPI(uuid.New(), uuid.New(), "https://kahanets.org", fixture, false, "")
	if err != nil {
		t.Fatal(err)
	}
	read := func() (*httptest.ResponseRecorder, map[string]json.RawMessage) {
		w := httptest.NewRecorder()
		api.ServeHTTP(w, httptest.NewRequest("GET", "https://kahanets.org"+ContentAPIPath+"/forms?key=contact", nil))
		var dto map[string]json.RawMessage
		_ = json.Unmarshal(w.Body.Bytes(), &dto)
		return w, dto
	}
	plain, dto := read()
	if plain.Code != 200 || dto["recaptcha"] != nil || !strings.Contains(string(dto["fields"]), `"key":"email"`) {
		t.Fatalf("unprotected definition: %d %s", plain.Code, plain.Body)
	}
	fixture.settings = storage.RecaptchaSettings{Enabled: true, SiteKey: "6Lc_public-site-key_0123456789abcdefghij", Version: 2}
	protected, dto := read()
	if protected.Code != 200 || string(dto["recaptcha"]) != `{"site_key":"6Lc_public-site-key_0123456789abcdefghij","field":"g-recaptcha-response"}` {
		t.Fatalf("protected definition: %d %s", protected.Code, protected.Body)
	}
	if protected.Header().Get("ETag") == plain.Header().Get("ETag") {
		t.Fatal("turning protection on kept the old validator")
	}
	// A key kept while protection is off is not advertised.
	fixture.settings.Enabled = false
	if _, dto := read(); dto["recaptcha"] != nil {
		t.Fatal("disabled protection advertised its key")
	}
	fixture.err = errors.New("database down")
	if failed, _ := read(); failed.Code < 500 {
		t.Fatalf("unreadable protection settings = %d", failed.Code)
	}
}
