package storage

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"
)

func registerEditorialTestMedia(t *testing.T, ctx context.Context, s *Store, site, fileID uuid.UUID, name, mime string) PrivateFileVersion {
	t.Helper()
	file, err := s.RegisterPrivateFileVersion(ctx, site, PrivateFileVersion{
		FileID: fileID, Checksum: strings.Repeat("a", 64), Size: 123, ContentType: mime, Name: name,
	})
	if err != nil {
		t.Fatal(err)
	}
	return file
}

func TestEditorialMediaContract(t *testing.T) {
	ctx, s, engine, dsn := contractStore(t, false)
	t.Run("WordPress attachment", func(t *testing.T) {
		second, err := Open(ctx, engine, dsn)
		if err != nil {
			t.Fatal(err)
		}
		defer second.Close()
		testWordPressAttachmentRegistration(t, ctx, s, second)
	})
	var sequence byte
	s.newID = func() (uuid.UUID, error) {
		sequence++
		return uuid.UUID{15: sequence}, nil
	}
	site, other := uuid.New(), uuid.New()
	image := registerEditorialTestMedia(t, ctx, s, site, uuid.Nil, "Café%_!photo", "image/png")
	document := registerEditorialTestMedia(t, ctx, s, site, image.FileID, "Café%_!report.png", "application/pdf")
	private := registerEditorialTestMedia(t, ctx, s, site, image.FileID, "Café%_!private", "image/jpeg")
	foreign := registerEditorialTestMedia(t, ctx, s, other, uuid.Nil, "Café%_!foreign", "image/png")
	decoy := registerEditorialTestMedia(t, ctx, s, site, uuid.Nil, "CaféAB!false-match", "image/png")
	ids := []uuid.UUID{document.ID, foreign.ID, private.ID, image.ID, image.ID, uuid.New(), decoy.ID}
	equalIDs := func(rows []EditorialMediaVersion, want []uuid.UUID) {
		t.Helper()
		got := make([]uuid.UUID, len(rows))
		for i, row := range rows {
			got[i] = row.VersionID
		}
		if rows == nil || !slices.Equal(got, want) {
			t.Fatalf("picked IDs = %v, want %v", got, want)
		}
	}
	summaries := func(includePrivate bool, requested []uuid.UUID) []EditorialMediaVersion {
		t.Helper()
		rows, err := s.EditorialMediaSummaries(ctx, site, requested, includePrivate)
		if err != nil {
			t.Fatal(err)
		}
		return rows
	}
	page := func(before uuid.UUID, limit int, prefix, kind string, includePrivate bool) []EditorialMediaVersion {
		t.Helper()
		rows, err := s.EditorialMediaVersions(ctx, site, before, limit, prefix, kind, includePrivate)
		if err != nil {
			t.Fatal(err)
		}
		return rows
	}
	equalIDs(summaries(false, ids), nil)
	if err := s.SetMediaEditorial(ctx, site, foreign.ID, true); !errors.Is(err, ErrNotFound) {
		t.Fatalf("cross-site share: %v", err)
	}
	for _, id := range []uuid.UUID{image.ID, document.ID, decoy.ID, image.ID} {
		if err := s.SetMediaEditorial(ctx, site, id, true); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.SetMediaEditorial(ctx, other, foreign.ID, true); err != nil {
		t.Fatal(err)
	}
	equalIDs(summaries(false, ids), []uuid.UUID{decoy.ID, document.ID, image.ID})
	equalIDs(summaries(true, ids), []uuid.UUID{decoy.ID, private.ID, document.ID, image.ID})
	equalIDs(page(uuid.Nil, 1, "Café%_!", "file", false), []uuid.UUID{document.ID})
	equalIDs(page(document.ID, 2, "Café%_!", "file", false), []uuid.UUID{image.ID})
	equalIDs(page(uuid.Nil, 5, "Café%_!", "image", false), []uuid.UUID{image.ID})
	equalIDs(page(uuid.Nil, 5, "Café%_!", "image", true), []uuid.UUID{private.ID, image.ID})
	equalIDs(page(uuid.Nil, 5, "café%_!", "image", true), nil)
	management, err := s.MediaVersions(ctx, site, image.FileID, uuid.Nil, 10)
	if err != nil || len(management) != 3 || management[0].Editorial || !management[1].Editorial || !management[2].Editorial {
		t.Fatalf("version management visibility: %v, %v", management, err)
	}
	checkTargets := func(targets map[uuid.UUID]bool, includePrivate bool) error {
		return s.runWrite(ctx, func(tx *sql.Tx) error {
			return s.checkDraftMediaTargets(ctx, tx, site, includePrivate, targets)
		})
	}
	imageTarget := map[uuid.UUID]bool{image.ID: true}
	if err := checkTargets(imageTarget, false); err != nil {
		t.Fatal(err)
	}
	for _, targets := range []map[uuid.UUID]bool{
		{image.ID: true, document.ID: true}, {private.ID: false}, {foreign.ID: false}, {uuid.New(): false},
	} {
		if err := checkTargets(targets, false); !errors.Is(err, ErrMediaReferenceUnavailable) {
			t.Fatalf("unavailable target accepted: %v", err)
		}
	}
	if err := s.SetMediaEditorial(ctx, site, image.ID, false); err != nil {
		t.Fatal(err)
	}
	equalIDs(summaries(false, ids), []uuid.UUID{decoy.ID, document.ID})
	if err := checkTargets(imageTarget, false); !errors.Is(err, ErrMediaReferenceUnavailable) {
		t.Fatalf("retracted target accepted: %v", err)
	}
	if err := checkTargets(imageTarget, true); err != nil {
		t.Fatal(err)
	}
}

func testWordPressAttachmentRegistration(t *testing.T, ctx context.Context, first, second *Store) {
	t.Helper()
	site := uuid.New()
	metadata := PrivateFileVersion{
		Checksum: strings.Repeat("b", 64), Size: 123, ContentType: "image/png", Name: "Café.png",
	}
	if _, err := first.WordPressAttachment(ctx, site, "the-export", 42); !errors.Is(err, ErrNotFound) {
		t.Fatalf("attachment lookup before registration: %v", err)
	}
	type registration struct {
		file    PrivateFileVersion
		created bool
		err     error
	}
	start, results := make(chan struct{}), make(chan registration, 2)
	for _, store := range []*Store{first, second} {
		go func() {
			<-start
			file, created, err := store.RegisterWordPressAttachment(ctx, site, "the-export", 42, metadata)
			results <- registration{file, created, err}
		}()
	}
	close(start)
	a, b := <-results, <-results
	if a.err != nil || b.err != nil || a.created == b.created || a.file != b.file ||
		a.file.ID == uuid.Nil || a.file.FileID == uuid.Nil || a.file.ID == a.file.FileID {
		t.Fatalf("concurrent registration: %+v, %+v", a, b)
	}
	if file, err := second.WordPressAttachment(ctx, site, "the-export", 42); err != nil || file != a.file {
		t.Fatalf("attachment lookup after registration: %+v, %v", file, err)
	}
	rows, err := first.MediaVersions(ctx, site, a.file.FileID, uuid.Nil, 10)
	if err != nil || len(rows) != 1 || rows[0].Editorial || rows[0].PrivateFileVersion != a.file {
		t.Fatalf("initial private versions: %+v, %v", rows, err)
	}
	if err := first.SetMediaEditorial(ctx, site, a.file.ID, true); err != nil {
		t.Fatal(err)
	}
	file, created, err := second.RegisterWordPressAttachment(ctx, site, "the-export", 42, metadata)
	if err != nil || created || file != a.file {
		t.Fatalf("retry after sharing: %+v, %v, %v", file, created, err)
	}
	for _, changed := range []PrivateFileVersion{
		{Checksum: metadata.Checksum, Size: metadata.Size, ContentType: metadata.ContentType, Name: "café.png"},
		{Checksum: strings.Repeat("a", 64), Size: metadata.Size, ContentType: metadata.ContentType, Name: metadata.Name},
		{Checksum: metadata.Checksum, Size: metadata.Size + 1, ContentType: metadata.ContentType, Name: metadata.Name},
		{Checksum: metadata.Checksum, Size: metadata.Size, ContentType: "image/jpeg", Name: metadata.Name},
	} {
		if _, created, err := second.RegisterWordPressAttachment(ctx, site, "the-export", 42, changed); created || !errors.Is(err, ErrConflict) {
			t.Fatalf("changed attachment: %+v, %v, %v", changed, created, err)
		}
	}
	rows, err = first.MediaVersions(ctx, site, a.file.FileID, uuid.Nil, 10)
	if err != nil || len(rows) != 1 || !rows[0].Editorial || rows[0].PrivateFileVersion != a.file {
		t.Fatalf("versions after retries: %+v, %v", rows, err)
	}
	for _, other := range []struct {
		site   uuid.UUID
		source string
		id     int64
	}{
		{uuid.New(), "the-export", 42},
		{site, "another-export", 42},
		{site, "the-export", 43},
	} {
		file, created, err := second.RegisterWordPressAttachment(ctx, other.site, other.source, other.id, metadata)
		if err != nil || !created || file.ID == a.file.ID || file.FileID == a.file.FileID {
			t.Fatalf("distinct attachment: %+v, %v, %v", file, created, err)
		}
	}
}

func TestEditorialMediaUpgrade(t *testing.T) {
	ctx, s, engine, dsn := openUpgradeFixture(t)
	migrateUpgradeFixture(t, ctx, engine, dsn, 82)
	site := uuid.New()
	old := registerEditorialTestMedia(t, ctx, s, site, uuid.Nil, "Legacy file", "application/pdf")
	migrateUpgradeFixture(t, ctx, engine, dsn, coreSchemaVersion)
	rows, err := s.EditorialMediaSummaries(ctx, site, []uuid.UUID{old.ID}, true)
	if err != nil || len(rows) != 1 || rows[0].Editorial || rows[0].Name != old.Name ||
		rows[0].FileID != old.FileID || rows[0].Bytes != old.Size || rows[0].DetectedType != old.ContentType {
		t.Fatalf("legacy metadata after migration: %v, %v", rows, err)
	}
	rows, err = s.EditorialMediaVersions(ctx, site, uuid.Nil, 10, "", "", false)
	if err != nil || rows == nil || len(rows) != 0 {
		t.Fatalf("legacy file exposed in picker: %v, %v", rows, err)
	}
}
