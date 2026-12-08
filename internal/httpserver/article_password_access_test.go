package httpserver

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

type readerAttemptStore struct {
	current storage.ArticlePasswordGate
	wait    time.Duration
	buckets []storage.SignInBucket
}

func (s *readerAttemptStore) ArticlePasswordPolicy(context.Context, uuid.UUID, uuid.UUID, string) (storage.ArticlePasswordGate, error) {
	return s.current, nil
}

func (s *readerAttemptStore) ReserveSignIn(_ context.Context, _ uuid.UUID, _ time.Time, _ time.Duration, buckets ...storage.SignInBucket) (time.Duration, error) {
	s.buckets = buckets
	return s.wait, nil
}

func TestArticleReaderUnlock(t *testing.T) {
	origin := url.URL{Scheme: "https", Host: "reader.example.test"}
	gate := storage.ArticlePasswordGate{SiteID: uuid.New(), HostID: uuid.New(), ContentID: uuid.New(), Path: "/article"}
	canonical := origin.JoinPath(gate.Path)
	store := &readerAttemptStore{current: gate, wait: 1500 * time.Millisecond}
	handler := NewArticlePasswordAccess(gate.SiteID, gate.HostID, origin, store, nil)
	post := func(originHeader, form string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(http.MethodPost, canonical.String(), strings.NewReader(form))
		req.Header.Set("Origin", originHeader)
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		response := httptest.NewRecorder()
		handler.unlock(response, req, gate, *canonical)
		if len(response.Result().Cookies()) > 0 {
			t.Fatal("unexpected reader cookie")
		}
		return response
	}
	if post("null", "password=fixture").Code != http.StatusForbidden ||
		post(origin.String(), "password=a&password=b").Code != http.StatusBadRequest ||
		post(origin.String(), "password="+strings.Repeat("x", 4096)).Code != http.StatusBadRequest || len(store.buckets) != 0 {
		t.Fatal("invalid forms must fail before reserving an attempt")
	}
	limited := post(origin.String(), "password=fixture")
	if limited.Code != http.StatusTooManyRequests || limited.Header().Get("Retry-After") != "2" ||
		len(store.buckets) != 2 || store.buckets[0].Digest == store.buckets[1].Digest {
		t.Fatal("reader attempts must honor both source and edition limits")
	}
	// Model a policy change between checking the password and issuing a cookie.
	secret := uuid.NewString()
	verifier, err := access.NewPasswordVerifier(secret)
	if err != nil {
		t.Fatal(err)
	}
	gate.Verifier, store.wait = verifier, 0
	store.current = gate
	store.current.Generation++
	if post(origin.String(), url.Values{"password": {secret}}.Encode()).Code != http.StatusConflict {
		t.Fatal("unlock should require the edition whose password was checked")
	}
}

func TestArticleReaderCookieScope(t *testing.T) {
	now := time.Unix(10_000, 0)
	gate := storage.ArticlePasswordGate{SiteID: uuid.New(), HostID: uuid.New(), ContentID: uuid.New(), Epoch: uuid.New(),
		Revision: 3, Generation: 5, Key: [32]byte{1, 2, 3}}
	expires := now.Add(time.Hour)
	value := issueArticleReaderCookie(gate, expires)
	if !validArticleReaderCookie(gate, value, now) || validArticleReaderCookie(gate, value, expires) ||
		value == issueArticleReaderCookie(gate, expires) {
		t.Fatal("expected an individually issued, expiring reader cookie")
	}
	for _, invalid := range []string{"", value + "=", strings.Repeat("a", len(value)), value[1:]} {
		if validArticleReaderCookie(gate, invalid, now) {
			t.Fatal("invalid reader cookie accepted")
		}
	}
	for _, change := range []func(*storage.ArticlePasswordGate){
		func(g *storage.ArticlePasswordGate) { g.SiteID = uuid.New() }, func(g *storage.ArticlePasswordGate) { g.HostID = uuid.New() },
		func(g *storage.ArticlePasswordGate) { g.ContentID = uuid.New() }, func(g *storage.ArticlePasswordGate) { g.Epoch = uuid.New() },
		func(g *storage.ArticlePasswordGate) { g.Revision++ }, func(g *storage.ArticlePasswordGate) { g.Generation++ },
		func(g *storage.ArticlePasswordGate) { g.Key[0]++ },
	} {
		other := gate
		change(&other)
		if validArticleReaderCookie(other, value, now) {
			t.Fatal("reader cookie escaped its site, host, article, policy, edition or installation")
		}
	}
}
