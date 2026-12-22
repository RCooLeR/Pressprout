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
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/builtinmodules"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func TestChangedQualitySweepCLIContract(t *testing.T) {
	engine, dsn := storage.Engine(os.Getenv("PRESSPROUT_TEST_ENGINE")), os.Getenv("PRESSPROUT_TEST_DSN")
	if os.Getenv("PRESSPROUT_TEST_DISPOSABLE") != "1" || os.Getenv("PRESSPROUT_TEST_DATABASE") == "" || dsn == "" || engine == "" {
		t.Skip("requires an explicitly disposable quality queue database")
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
	actor, err := store.CreateSiteUser(ctx, site, "work-owner", "fixture-verifier", storage.UserGrant{Role: "admin"}, true)
	must(err)
	const badLink = `{"format":"pressprout.blocks","version":1,"blocks":[{"id":"019ab080-0000-7000-8000-000000000003","type":"core.rich-text","version":1,"attrs":{"document":{"type":"doc","content":[{"type":"paragraph","content":[{"type":"text","text":"Read more","marks":[{"type":"link","attrs":{"href":"/retired-local-path"}}]}]}]}}}]}`
	saved, err := store.CreateDraft(ctx, storage.CreateDraftInput{SiteID: site, TypeID: typ, OwnerID: actor, EditorID: actor,
		Title: "Pending quality", Locale: "en", Body: []byte(badLink)})
	must(err)
	dir := t.TempDir()
	credentials := filepath.Join(dir, "source.dsn")
	must(os.WriteFile(credentials, []byte(dsn), 0600))
	const originString = "https://quality.example"
	args := []string{"pressprout", "--engine", string(engine), "--dsn-file", credentials, "quality", "sweep",
		"--site-id", site.String(), "--host-id", host.String(), "--actor-id", actor.String(), "--public-origin", originString,
		"--themes-dir", filepath.Join(dir, "themes"), "--changed-only", "--page-size", "1"}
	run := func(want qualityWorkReceipt) {
		t.Helper()
		var output bytes.Buffer
		must(Run(ctx, args, &output))
		var got qualityWorkReceipt
		must(json.Unmarshal(output.Bytes(), &got))
		if got != want {
			t.Fatalf("changed-only receipt: got %+v, want %+v", got, want)
		}
	}
	run(qualityWorkReceipt{Claimed: 1, Checked: 1})
	run(qualityWorkReceipt{ReadyDrained: true})

	save := func(prior storage.Snapshot, body string) storage.Snapshot {
		t.Helper()
		next, err := store.SaveDraft(ctx, storage.SaveDraftInput{ContentID: prior.ContentID, TypeID: typ, EditorID: actor,
			ExpectedVersion: prior.Version, Title: prior.Title, Body: []byte(body)})
		must(err)
		return next
	}
	current := save(saved, badLink)
	origin, err := url.Parse(originString)
	must(err)
	transient := func(context.Context, *url.URL) (int, error) { return http.StatusServiceUnavailable, nil }
	receipt, err := changedQualityBatch(ctx, store, site, actor, origin, transient, 2)
	must(err)
	if receipt != (qualityWorkReceipt{Claimed: 1, Checked: 1, Deferred: 1, UncheckedLinks: 1, ReadyDrained: true}) {
		t.Fatalf("a partial result was not deferred: %+v", receipt)
	}
	query := storage.QualityQuery{SiteID: site, ActorID: actor, ContentID: saved.ContentID, State: "open", Rule: "broken_local_link", Limit: 2}
	findings, err := store.ContentQualityFindings(ctx, query)
	must(err)
	if len(findings) != 1 || findings[0].CheckedRevision != saved.Revision {
		t.Fatalf("partial check changed the previous link finding: %+v", findings)
	}
	run(qualityWorkReceipt{ReadyDrained: true})
	save(current, "[]")
	run(qualityWorkReceipt{Claimed: 1, Checked: 1})
	findings, err = store.ContentQualityFindings(ctx, query)
	must(err)
	if len(findings) != 0 {
		t.Fatalf("successful recheck did not close obsolete findings: %+v", findings)
	}
	if err := Run(ctx, append(args, "--checkpoint", filepath.Join(dir, "checkpoint.json")), io.Discard); err == nil {
		t.Fatal("changed-only sweep accepted a checkpoint file")
	}

	module := func(on bool) {
		t.Helper()
		_, err := store.SetModule(ctx, builtinmodules.Quality, on)
		must(err)
	}
	status, err := store.ContentStatus(ctx, site, saved.ContentID)
	must(err)
	current.Version = status.Version
	current = save(current, badLink)
	probes := 0
	switched := func(context.Context, *url.URL) (int, error) {
		if probes++; probes == 1 {
			module(false)
		}
		return http.StatusNotFound, nil
	}
	loop, stop := context.WithCancel(ctx)
	defer stop()
	var receipts []qualityWorkReceipt
	err = runChangedQuality(loop, store, site, actor, origin, switched, 2, time.Millisecond, json.NewEncoder(qualityOutput(func(raw []byte) {
		var receipt qualityWorkReceipt
		must(json.Unmarshal(raw, &receipt))
		receipts = append(receipts, receipt)
		switch len(receipts) {
		case 1:
			work, err := store.ContentQualityWorkStatus(ctx, site, actor, saved.ContentID)
			must(err)
			findings, err := store.ContentQualityFindings(ctx, query)
			must(err)
			if work == nil || work.Revision != current.Revision || len(findings) != 0 {
				t.Fatalf("a check that outlived the module lost its work or recorded findings: %+v, %+v", work, findings)
			}
			save(current, badLink) // Ready at once, so only the switch holds it back.
		case 2:
			module(true)
		case 3:
			stop()
		}
	})))
	want := []qualityWorkReceipt{{Claimed: 1, Deferred: 1, Paused: true}, {Paused: true}, {Claimed: 1, Checked: 1, ReadyDrained: true}}
	if !errors.Is(err, context.Canceled) || !slices.Equal(receipts, want) || probes != 2 {
		t.Fatalf("switched changed-only sweep: %+v after %d probes, %v", receipts, probes, err)
	}
	findings, err = store.ContentQualityFindings(ctx, query)
	must(err)
	if len(findings) != 1 {
		t.Fatalf("the resumed sweep recorded %d findings", len(findings))
	}
}
