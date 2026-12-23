package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/builtinmodules"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

type interruptedQualityOutput struct{}

func (interruptedQualityOutput) Write([]byte) (int, error) { return 0, io.ErrClosedPipe }

// Exercise the normal CLI with a durable cursor. A stopped pass must retain
// its processed page and a later completed pass must recheck older articles.
func TestQualitySweepCLIContract(t *testing.T) {
	engine, dsn := storage.Engine(os.Getenv("PRESSPROUT_TEST_ENGINE")), os.Getenv("PRESSPROUT_TEST_DSN")
	if os.Getenv("PRESSPROUT_TEST_DISPOSABLE") != "1" || os.Getenv("PRESSPROUT_TEST_DATABASE") == "" || dsn == "" || engine == "" {
		t.Skip("requires an explicitly disposable quality sweep database")
	}
	ctx := t.Context()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(storage.Migrate(ctx, engine, dsn))
	store, err := storage.Open(ctx, engine, dsn)
	must(err)
	t.Cleanup(func() { _ = store.Close() })
	site, host, typ := uuid.New(), uuid.New(), uuid.New()
	must(store.ProvisionType(ctx, storage.TypeDefinition{SiteID: site, TypeID: typ, Namespace: "quality", Key: "article", Label: "Article"}))
	actor, err := store.CreateSiteUser(ctx, site, "sweep-owner", "fixture-verifier", storage.UserGrant{Role: "admin"}, true)
	must(err)
	const badLink = `{"format":"pressprout.blocks","version":1,"blocks":[{"id":"019ab080-0000-7000-8000-000000000003","type":"core.rich-text","version":1,"attrs":{"document":{"type":"doc","content":[{"type":"paragraph","content":[{"type":"text","text":"Read more","marks":[{"type":"link","attrs":{"href":"/retired-local-path"}}]}]}]}}}]}`
	var saved []storage.Snapshot
	for _, locale := range []string{"en", "uk"} {
		item, err := store.CreateDraft(ctx, storage.CreateDraftInput{SiteID: site, TypeID: typ, OwnerID: actor, EditorID: actor,
			Title: "Quality sweep " + locale, Locale: locale, Body: []byte(badLink)})
		must(err)
		saved = append(saved, item)
	}
	dir := t.TempDir()
	credentials, checkpoint := filepath.Join(dir, "source.dsn"), filepath.Join(dir, "cursor.json")
	must(os.WriteFile(credentials, []byte(dsn), 0600))
	args := []string{"pressprout", "--engine", string(engine), "--dsn-file", credentials, "quality", "sweep", "--site-id", site.String(),
		"--host-id", host.String(), "--actor-id", actor.String(), "--public-origin", "https://quality.example",
		"--themes-dir", filepath.Join(dir, "themes"), "--checkpoint", checkpoint, "--page-size", "1"}
	if err := Run(ctx, args, interruptedQualityOutput{}); !errors.Is(err, io.ErrClosedPipe) {
		t.Fatalf("interrupted pass returned %v", err)
	}
	cursor := qualityCursor{Site: site, Host: host, Actor: actor, Origin: "https://quality.example"}
	must(loadQualityCursor(checkpoint, &cursor))
	if cursor.Complete || cursor.After == uuid.Nil {
		t.Fatal("interrupted pass did not record its completed page")
	}
	var output bytes.Buffer
	must(Run(ctx, args, &output))
	var page struct {
		Checked  int  `json:"checked"`
		Complete bool `json:"pass_complete"`
	}
	must(json.Unmarshal(output.Bytes(), &page))
	if !page.Complete || page.Checked != 1 || strings.Contains(output.String(), "retired-local-path") {
		t.Fatal("resumed sweep repeated the first page or disclosed a private editing detail")
	}
	query := storage.QualityQuery{SiteID: site, ActorID: actor, State: "open", Rule: "broken_local_link", Limit: 3}
	open, err := store.ContentQualityFindings(ctx, query)
	must(err)
	if len(open) != 2 {
		t.Fatalf("expected one open finding for each article, got %d", len(open))
	}
	_, err = store.SaveDraft(ctx, storage.SaveDraftInput{ContentID: saved[0].ContentID, TypeID: typ, EditorID: actor,
		ExpectedVersion: saved[0].Version, Title: saved[0].Title, Body: []byte("[]")})
	must(err)
	must(Run(ctx, args, io.Discard))
	open, err = store.ContentQualityFindings(ctx, query)
	must(err)
	if len(open) != 1 || open[0].ContentID != saved[1].ContentID {
		t.Fatal("a later full pass failed to resolve the removed link")
	}
	// A partial URL baseline may close only the checks it re-observes. The
	// ordinary article sweep must never erase an operator's outstanding case.
	baseline := filepath.Join(dir, "addresses.json")
	writeBaseline := func(entries []urlExpectation) {
		raw, err := json.Marshal(entries)
		must(err)
		must(os.WriteFile(baseline, raw, 0600))
	}
	addresses := []urlExpectation{
		{ID: "old-guide", Path: "/old-guide", Status: 200, ContentID: saved[0].ContentID},
		{ID: "old-index", Path: "/old-index", Status: 200, ContentID: saved[0].ContentID},
	}
	verify := []string{"pressprout", "--engine", string(engine), "--dsn-file", credentials, "verify-urls", "--site-id", site.String(),
		"--host-id", host.String(), "--public-origin", "https://quality.example", "--themes-dir", filepath.Join(dir, "themes"),
		"--baseline", baseline, "--record-quality-as", actor.String(), "--baseline-id", "cutover"}
	writeBaseline(addresses)
	if err := Run(ctx, verify, io.Discard); err == nil || !strings.Contains(err.Error(), "2 of 2 URL checks failed") {
		t.Fatalf("unexpected recorded URL baseline result: %v", err)
	}
	query.Rule = "url_baseline"
	open, err = store.ContentQualityFindings(ctx, query)
	must(err)
	if len(open) != 2 {
		t.Fatal("URL baseline failed to create distinct findings for the same article")
	}
	addresses[0].Status = 404
	writeBaseline(addresses[:1])
	must(Run(ctx, verify, io.Discard))
	must(Run(ctx, args, io.Discard))
	open, err = store.ContentQualityFindings(ctx, query)
	must(err)
	if len(open) != 1 || !strings.HasSuffix(open[0].Occurrence, "/cutover/old-index") {
		t.Fatal("a partial baseline or ordinary scan overwrote a separate observation")
	}

	// Switching the module off during a pass stops it at the article being
	// checked. The checkpoint resumes there once the module is on again.
	current, err := store.ContentStatus(ctx, site, saved[0].ContentID)
	must(err)
	_, err = store.SaveDraft(ctx, storage.SaveDraftInput{ContentID: saved[0].ContentID, TypeID: typ, EditorID: actor,
		ExpectedVersion: current.Version, Title: saved[0].Title, Body: []byte(badLink)})
	must(err)
	module := func(on bool) {
		t.Helper()
		_, err := store.SetModule(ctx, builtinmodules.Quality, on)
		must(err)
	}
	origin, err := url.Parse("https://quality.example")
	must(err)
	probes, offAt := 0, 2
	check := func(context.Context, *url.URL) (int, error) {
		if probes++; probes == offAt {
			module(false)
		}
		return http.StatusOK, nil
	}
	start := qualityCursor{Site: site, Host: host, Actor: actor, Origin: origin.String()}
	loop, stop := context.WithCancel(ctx)
	defer stop()
	var receipts []qualityPassReceipt
	var resume uuid.UUID
	err = runFullQuality(loop, store, origin, check, 2, time.Millisecond, checkpoint, start, json.NewEncoder(qualityOutput(func(raw []byte) {
		var receipt qualityPassReceipt
		must(json.Unmarshal(raw, &receipt))
		receipts = append(receipts, receipt)
		switch len(receipts) {
		case 1:
			reached := start
			must(loadQualityCursor(checkpoint, &reached))
			resume = reached.After
			if reached.Complete || resume == uuid.Nil {
				t.Fatal("a paused sweep lost the article it had reconciled")
			}
		case 2:
			module(true)
		case 3:
			stop()
		}
	})))
	want := []qualityPassReceipt{{Checked: 1, Paused: true}, {Paused: true}, {Checked: 1, Complete: true}}
	if !errors.Is(err, context.Canceled) || !slices.Equal(receipts, want) || probes != 3 {
		t.Fatalf("switched sweep: %+v after %d probes, %v", receipts, probes, err)
	}
	query.Rule = "broken_local_link"
	open, err = store.ContentQualityFindings(ctx, query)
	must(err)
	if len(open) != 0 {
		t.Fatal("the resumed sweep skipped the article it was checking")
	}
	probes, offAt = 0, 1
	if err := runFullQuality(ctx, store, origin, check, 2, 0, "", start, json.NewEncoder(io.Discard)); err == nil || !strings.Contains(err.Error(), "quality module is off") {
		t.Fatalf("a single pass cut short by the switch returned %v", err)
	}
	if err := Run(ctx, verify, io.Discard); !errors.Is(err, storage.ErrModuleDisabled) {
		t.Fatalf("a URL baseline was recorded while the module is off: %v", err)
	}
}

type qualityOutput func([]byte)

func (f qualityOutput) Write(raw []byte) (int, error) {
	f(raw)
	return len(raw), nil
}
