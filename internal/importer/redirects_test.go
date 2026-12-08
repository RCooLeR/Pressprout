package importer

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func TestRedirectCSVPreflight(t *testing.T) {
	origin, _ := url.Parse("https://legacy.example")
	plan, err := ReadWordPressRedirects(strings.NewReader("\ufeffsource,destination,matching,type,status,ignore\r\n"+
		"outer,/middle,exact,307,active,\r\nmiddle,https://LEGACY.example:443/en/guide/,exact,301,active,\r\n"+
		"permanent,/temporary,exact,301,active,\r\ntemporary,/dest,exact,302,active,\r\n"+
		"cycle-a,/cycle-b,,301,,\r\ncycle-b,/cycle-a,,301,,\r\n"+
		"alias,https://other.example/private?token=hidden,,301,,\r\n"+
		"retired,/ignored,,,inactive,\r\n%61lias,/dest,,301,,\r\n"+
		"old-download,/download/manual,,301,,\r\n"+
		"/%72obots.txt,/target,,,,\r\n"+
		"pattern,/target,regex,301,,\r\nlegal,,exact,451,,\r\n"), "rank-math", origin)
	if err != nil {
		t.Fatal(err)
	}
	report, err := plan.Reconcile(t.Context(), nil, RedirectCSVOptions{})
	if !errors.Is(err, ErrUnreconciled) || !report.Complete || report.Records != 13 || report.Processed != 13 ||
		report.Outcomes["ready"] != 4 || report.Outcomes["inactive"] != 1 || report.Outcomes["review"] != 8 ||
		report.Reasons["redirect_cycle"] != 2 || report.Reasons["duplicate_source"] != 2 ||
		report.Reasons["temporary_intermediate"] != 1 || report.Reasons["unsupported_http_status"] != 1 {
		t.Fatalf("unexpected preview: %+v (%v)", report, err)
	}
	if first := plan.rows[0]; first.source != "/outer" || first.target != "/en/guide" || first.status != 307 ||
		plan.rows[9].target != "/download/manual" || plan.rows[10].source != "" {
		t.Fatalf("source routing or canonicalization changed: %+v", plan.rows)
	}
	for _, bad := range []string{"source,source,destination\nx,y,z\n", "source\nx\n", "source,destination\na,b\nmalformed\n", "source,destination\na,\xff\n"} {
		if _, err := ReadWordPressRedirects(strings.NewReader(bad), "rank-math", origin); err == nil {
			t.Fatal("invalid envelope accepted")
		}
	}
	for _, raw := range []string{"//other.example/path", "https://user:pw@legacy.example/path", "https://legacy.example:8443/path", "/p?x=1", "/p#f", "/x%2Fy"} {
		if got := localRedirectPath(raw, "rank-math", origin, storage.NormalizeArticleRedirectPath); got != "" {
			t.Fatalf("unexpected converted path %q", got)
		}
	}
}

type redirectRunFixture struct {
	contentID                 uuid.UUID
	lookups, versions, writes int
	failAt                    int
}

func (f *redirectRunFixture) ResolvePublic(context.Context, uuid.UUID, uuid.UUID, string) (storage.PublishedItem, bool, error) {
	f.lookups++
	return storage.PublishedItem{ContentID: f.contentID}, false, nil
}

func (f *redirectRunFixture) ContentStatus(context.Context, uuid.UUID, uuid.UUID) (storage.ContentStatus, error) {
	f.versions++
	return storage.ContentStatus{Version: 1}, nil
}

func (f *redirectRunFixture) ImportArticleRedirect(_ context.Context, change storage.PublicationChange, _ uuid.UUID, _ string, _ int, expectedCanonical string) (int64, error) {
	f.writes++
	if f.writes == f.failAt {
		return 0, context.Canceled
	}
	if change.ExpectedVersion != int64(f.writes) || expectedCanonical != "/en/current" {
		return 0, errors.New("incorrect canonical or cached version")
	}
	return change.ExpectedVersion + 1, nil
}

func TestRedirectCSVLongChainAndPartialReceipt(t *testing.T) {
	// A long chain is valid CSV. Resolve it iteratively and share one target
	// lookup across all of its aliases while checking each write's version.
	const size = 5000
	var csv strings.Builder
	csv.WriteString("Origin,Target,Type,Format\n")
	for i := range size - 1 {
		fmt.Fprintf(&csv, "/path/%d,/path/%d,301,plain\n", i, i+1)
	}
	fmt.Fprintf(&csv, "/path/%d,/en/current,301,plain\n", size-1)
	csv.WriteString("/blocked,,410,plain\n")
	plan, err := ReadWordPressRedirects(strings.NewReader(csv.String()), "yoast", nil)
	if err != nil {
		t.Fatal(err)
	}
	opts := RedirectCSVOptions{SiteID: uuid.New(), HostID: uuid.New(), ActorID: uuid.New()}
	f := &redirectRunFixture{contentID: uuid.New(), failAt: 3}
	partial, err := plan.Reconcile(t.Context(), f, opts)
	if !errors.Is(err, context.Canceled) || partial.Complete || len(partial.Details) != 2 || partial.Processed != 2 {
		t.Fatalf("partial import lost its receipt: %+v, %v", partial, err)
	}
	f = &redirectRunFixture{contentID: uuid.New()}
	report, err := plan.Reconcile(t.Context(), f, opts)
	if !errors.Is(err, ErrUnreconciled) || f.lookups != 1 || f.versions != 1 || f.writes != size ||
		report.Outcomes["created"] != size || len(report.Details) != maxReportDetails || report.OmittedDetails != size+1-maxReportDetails ||
		report.Details[0].Reason != "unsupported_http_status" {
		t.Fatalf("long-chain receipt: writes=%d lookups=%d versions=%d kept=%d omitted=%d err=%v", f.writes, f.lookups, f.versions, len(report.Details), report.OmittedDetails, err)
	}
}
