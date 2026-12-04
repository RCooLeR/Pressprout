package app

import (
	"net/http/httptest"
	"testing"
)

func TestConsentRegionTrust(t *testing.T) {
	denied, err := newConsentRegionResolver(nil)
	if err != nil {
		t.Fatal(err)
	}
	trusted, err := newConsentRegionResolver([]string{"10.20.0.0/24"})
	if err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest("GET", "https://example.test", nil)
	r.RemoteAddr = "10.20.0.2:1234"
	r.Header.Set("X-Pressprout-Country", "US")
	r.Header.Set("X-Pressprout-Subdivision", "US-CA")
	unknown, err := denied(r)
	if err != nil || unknown.Country != "" {
		t.Fatal("region trusted by default", err)
	}
	selected, err := trusted(r)
	if err != nil || selected.Country != "US" || selected.Subdivision != "US-CA" || len(selected.ResolutionVersion) != 64 {
		t.Fatal("trusted proxy not resolved", err)
	}
	r.RemoteAddr = "203.0.113.2:1234"
	r.Header.Set("X-Forwarded-For", "10.20.0.2")
	unknown, err = trusted(r)
	if err != nil || unknown.Country != "" {
		t.Fatal("XFF crossed direct-peer boundary", err)
	}
	r.RemoteAddr = "10.20.0.2:1234"
	r.Header.Add("X-Pressprout-Country", "GB")
	unknown, err = trusted(r)
	if err != nil || unknown.Country != "" {
		t.Fatal("duplicate region header accepted", err)
	}
	if _, err = newConsentRegionResolver([]string{"not-a-network"}); err == nil {
		t.Fatal("invalid region proxy accepted")
	}
}
