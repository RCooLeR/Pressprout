package consentservice

import (
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/RCooLeR/consent"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func TestConsentHistoryBoundedEncoding(t *testing.T) {
	v := Policies{Policies: []consent.Policy{{Site: "first"}, {Site: "second"}}}
	got, err := encodeData(v)
	if err != nil {
		t.Fatal(err)
	}
	want, err := json.Marshal(v)
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatal("history encoding changed")
	}
	large := Policies{Policies: make([]consent.Policy, 160)}
	for i := range large.Policies {
		large.Policies[i].Site = strings.Repeat("<", 50000)
	}
	if _, err = encodeData(large); !errors.Is(err, storage.ErrInvalid) {
		t.Fatalf("oversize history accepted: %v", err)
	}
}
