package storage

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestMediaLibraryContract(t *testing.T) {
	ctx, s, _, _ := contractStore(t, false)
	var sequence byte
	s.newID = func() (uuid.UUID, error) {
		sequence++
		return uuid.UUID{0: 0x4d, 1: 0x4c, 15: sequence}, nil
	}
	clock := time.Date(2026, 10, 31, 23, 59, 59, 0, time.UTC)
	s.now = func() time.Time { return clock }
	site, other := uuid.New(), uuid.New()
	register := func(siteID, fileID uuid.UUID, name, mime string) PrivateFileVersion {
		t.Helper()
		version, err := s.RegisterPrivateFileVersion(ctx, siteID, PrivateFileVersion{
			FileID: fileID, Checksum: strings.Repeat("b", 64), Size: 321, ContentType: mime, Name: name})
		if err != nil {
			t.Fatal(err)
		}
		return version
	}
	original := register(site, uuid.Nil, "reading-room.png", "image/png")
	clock = clock.Add(2 * time.Second) // November 2026, UTC
	replacement := register(site, original.FileID, "reading-room-east.png", "image/png")
	plan := register(site, uuid.Nil, "plot-map_2027.pdf", "application/pdf")
	archive := register(site, uuid.Nil, "plot-rules.zip", "application/zip")
	text := register(site, uuid.Nil, "notes.txt", "text/plain; charset=utf-8")
	foreign := register(other, uuid.Nil, "reading-room.png", "image/png")

	list := func(q MediaLibraryQuery) []MediaLibraryItem {
		t.Helper()
		if q.SiteID == uuid.Nil {
			q.SiteID = site
		}
		if q.Limit == 0 {
			q.Limit = 50
		}
		items, err := s.MediaLibrary(ctx, q)
		if err != nil {
			t.Fatal(err)
		}
		return items
	}
	ids := func(items []MediaLibraryItem) []uuid.UUID {
		got := make([]uuid.UUID, len(items))
		for i, item := range items {
			got[i] = item.ID
		}
		return got
	}
	expect := func(name string, items []MediaLibraryItem, want ...uuid.UUID) {
		t.Helper()
		if got := ids(items); !slices.Equal(got, want) {
			t.Fatalf("%s: got %v, want %v", name, got, want)
		}
	}

	files := list(MediaLibraryQuery{Files: true})
	expect("files", files, text.ID, archive.ID, plan.ID, replacement.ID)
	if files[3].VersionCount != 2 || files[3].Attached || files[0].VersionCount != 1 {
		t.Fatalf("file view counts: %+v", files)
	}
	expect("versions", list(MediaLibraryQuery{}), text.ID, archive.ID, plan.ID, replacement.ID, original.ID)
	expect("file versions", list(MediaLibraryQuery{FileID: original.FileID}), replacement.ID, original.ID)
	expect("images", list(MediaLibraryQuery{Files: true, Type: "image"}), replacement.ID)
	expect("documents", list(MediaLibraryQuery{Files: true, Type: "document"}), text.ID, plan.ID)
	expect("archives", list(MediaLibraryQuery{Files: true, Type: "archive"}), archive.ID)
	expect("other", list(MediaLibraryQuery{Files: true, Type: "other"}))
	november := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	expect("november", list(MediaLibraryQuery{Files: true, From: november, Until: november.AddDate(0, 1, 0)}),
		text.ID, archive.ID, plan.ID, replacement.ID)
	expect("october versions", list(MediaLibraryQuery{From: november.AddDate(0, -1, 0), Until: november}), original.ID)
	// The file view dates a file by its newest version only.
	expect("october files", list(MediaLibraryQuery{Files: true, From: november.AddDate(0, -1, 0), Until: november}))
	expect("literal prefix", list(MediaLibraryQuery{Files: true, Prefix: "plot-map_"}), plan.ID)
	expect("wildcard prefix", list(MediaLibraryQuery{Files: true, Prefix: "plot-map%"}))
	expect("page", list(MediaLibraryQuery{Files: true, Before: archive.ID, Limit: 1}), plan.ID)
	expect("other site", list(MediaLibraryQuery{SiteID: other, Files: true}), foreign.ID)
	for _, bad := range []MediaLibraryQuery{
		{SiteID: site, Limit: 10, Type: "font"},
		{SiteID: site, Limit: 10, Files: true, FileID: original.FileID},
		{SiteID: site, Limit: 10, Prefix: "a/b"},
		{SiteID: site, Limit: 10, From: november, Until: november},
		{SiteID: site, Limit: 0},
	} {
		if _, err := s.MediaLibrary(ctx, bad); !errors.Is(err, ErrInvalid) {
			t.Fatalf("query %+v: got %v, want ErrInvalid", bad, err)
		}
	}

	months, err := s.MediaLibraryMonths(ctx, site)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(months, []MediaMonth{{Month: "2026-11", Files: 4}}) {
		t.Fatalf("months = %+v", months)
	}

	if _, err := s.CreateDownloadPackage(ctx, DownloadPackageInput{SiteID: site, Versions: []uuid.UUID{plan.ID}, Label: "Plot map"}); err != nil {
		t.Fatal(err)
	}
	versions := list(MediaLibraryQuery{FileID: plan.FileID})
	if len(versions) != 1 || !versions[0].Attached || !versions[0].UsedByPackage || versions[0].UsedByVideo || versions[0].UsedByRevision {
		t.Fatalf("package usage %+v", versions)
	}
	attached := list(MediaLibraryQuery{Files: true, Type: "document"})
	if !attached[1].Attached || attached[0].Attached {
		t.Fatalf("attachment flags: %+v", attached)
	}
	expect("unattached", list(MediaLibraryQuery{Files: true, Unattached: true}), text.ID, archive.ID, replacement.ID)
	if err := s.DeleteMediaFile(ctx, site, plan.FileID); !errors.Is(err, ErrMediaInUse) {
		t.Fatalf("delete attached file: %v", err)
	}

	saved, err := s.SetMediaTexts(ctx, site, replacement.ID, "uk", 0, " Читальна зала ", "Східне крило.")
	if err != nil || saved.Revision != 1 || saved.Alt != "Читальна зала" || saved.Locale != "uk" {
		t.Fatalf("save texts: %+v, %v", saved, err)
	}
	if stale, err := s.SetMediaTexts(ctx, site, replacement.ID, "uk", 0, "Other", ""); !errors.Is(err, ErrConflict) || stale.Revision != 1 {
		t.Fatalf("stale texts: %+v, %v", stale, err)
	}
	if same, err := s.SetMediaTexts(ctx, site, replacement.ID, "uk", 1, "Читальна зала", "Східне крило."); err != nil || same.Revision != 1 {
		t.Fatalf("unchanged texts: %+v, %v", same, err)
	}
	if cleared, err := s.SetMediaTexts(ctx, site, replacement.ID, "uk", 1, "", ""); err != nil || cleared.Revision != 2 || cleared.Alt != "" {
		t.Fatalf("clear texts: %+v, %v", cleared, err)
	}
	if english, err := s.SetMediaTexts(ctx, site, replacement.ID, "EN-us", 0, "The reading room", ""); err != nil || english.Locale != "en-US" {
		t.Fatalf("canonical locale: %+v, %v", english, err)
	}
	if read, err := s.GetMediaTexts(ctx, site, replacement.ID, "en-US"); err != nil || read.Alt != "The reading room" || read.Revision != 1 {
		t.Fatalf("read texts: %+v, %v", read, err)
	}
	if empty, err := s.GetMediaTexts(ctx, site, original.ID, "uk"); err != nil || empty.Revision != 0 || empty.Alt != "" {
		t.Fatalf("missing texts: %+v, %v", empty, err)
	}
	if _, err := s.GetMediaTexts(ctx, other, replacement.ID, "uk"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("foreign texts: %v", err)
	}
	for _, bad := range []struct{ locale, alt string }{{"en_US", ""}, {"", ""}, {"uk", strings.Repeat("a", MaxMediaAltBytes+1)}, {"uk", "bell\a"}} {
		if _, err := s.SetMediaTexts(ctx, site, replacement.ID, bad.locale, 0, bad.alt, ""); !errors.Is(err, ErrInvalid) {
			t.Fatalf("texts %q: %v", bad.locale, err)
		}
	}
	if _, err := s.SetImageDescription(ctx, site, original.ID, 0, "Reading tables under tall windows"); err != nil {
		t.Fatal(err)
	}

	if err := s.DeleteMediaFile(ctx, other, original.FileID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("delete from another site: %v", err)
	}
	if err := s.DeleteMediaFile(ctx, site, original.FileID); err != nil {
		t.Fatal(err)
	}
	expect("after delete", list(MediaLibraryQuery{}), text.ID, archive.ID, plan.ID)
	if _, err := s.GetMediaTexts(ctx, site, replacement.ID, "uk"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("texts after delete: %v", err)
	}
	var orphans int
	if err := s.db.QueryRowContext(ctx, s.bind(`SELECT (SELECT COUNT(*) FROM media_texts WHERE site_id=?)
		+(SELECT COUNT(*) FROM image_descriptions WHERE site_id=?)+(SELECT COUNT(*) FROM image_description_terms WHERE site_id=?)`),
		s.id(site), s.id(site), s.id(site)).Scan(&orphans); err != nil || orphans != 0 {
		t.Fatalf("owned rows after delete: %d, %v", orphans, err)
	}
	if err := s.DeleteMediaFile(ctx, site, original.FileID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("repeated delete: %v", err)
	}
	expect("other site kept", list(MediaLibraryQuery{SiteID: other}), foreign.ID)
}
