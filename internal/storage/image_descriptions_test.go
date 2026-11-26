package storage

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestImageDescriptionContract(t *testing.T) {
	ctx, store, _, _ := contractStore(t, false)
	site, foreign := uuid.New(), uuid.New()
	want := func(err, expected error) {
		t.Helper()
		if !errors.Is(err, expected) {
			t.Fatalf("error = %v, want %v", err, expected)
		}
	}
	rendition := &FeaturedRendition{Checksum: strings.Repeat("b", 64), Size: 80, Width: 64, Height: 48}
	add := func(site, file uuid.UUID, name, mime string, shared, inline bool) uuid.UUID {
		t.Helper()
		version := registerEditorialTestMedia(t, ctx, store, site, file, name, mime)
		want(store.SetMediaEditorial(ctx, site, version.ID, shared), nil)
		want(store.SetFeaturedRendition(ctx, site, version.ID, rendition), nil)
		if inline {
			want(store.SetInlineRendition(ctx, site, version.ID, rendition), nil)
		}
		return version.ID
	}
	set := func(site, id uuid.UUID, rev int64, description string, newRevision int64) {
		t.Helper()
		result, err := store.SetImageDescription(ctx, site, id, rev, description)
		want(err, nil)
		if result.Revision != newRevision || result.Description != description {
			t.Fatalf("description write result = %+v", result)
		}
	}

	file := uuid.New()
	id := add(site, file, "Literal%_! Image", "image/jpeg", true, true)
	initial, err := store.GetImageDescription(ctx, site, id)
	want(err, nil)
	if initial != (ImageDescription{}) {
		t.Fatalf("initial description = %+v", initial)
	}
	const description = "Café façade,\r\nStraße!\tLondon."
	set(site, id, 0, description, 1)
	repeated, err := store.SetImageDescription(ctx, site, id, 1, "\t "+description+"\n")
	want(err, nil)
	if repeated != (ImageDescription{Description: description, Revision: 1}) {
		t.Fatalf("multiline description with surrounding whitespace = %+v", repeated)
	}
	conflict, err := store.SetImageDescription(ctx, site, id, 0, "Stale write")
	want(err, ErrConflict)
	if conflict.Revision != 1 {
		t.Fatalf("stale edit returned revision %d, want 1", conflict.Revision)
	}

	privateID := add(site, uuid.Nil, "Literal%_! Private", "image/jpeg", false, true)
	set(site, privateID, 0, description, 1)
	featuredID := add(site, uuid.Nil, "Literal%_! Featured only", "image/jpeg", true, false)
	set(site, featuredID, 0, description, 1)
	unsupportedID := add(site, uuid.Nil, "Literal%_! SVG", "image/svg+xml", true, true)
	set(site, unsupportedID, 0, description, 1)
	foreignID := add(foreign, uuid.Nil, "Literal%_! Foreign", "image/jpeg", true, true)
	set(foreign, foreignID, 0, description, 1)
	decoy := add(site, uuid.Nil, "LiteralXX! Decoy", "image/jpeg", true, true)
	set(site, decoy, 0, description, 1)
	partial := add(site, uuid.Nil, "Literal%_! Partial", "image/jpeg", true, true)
	set(site, partial, 0, "Café storefront", 1)
	sameFile := add(site, file, "Literal%_! Replacement", "image/png", true, true)
	replacement, err := store.GetImageDescription(ctx, site, sameFile)
	want(err, nil)
	if replacement != (ImageDescription{}) {
		t.Fatalf("replacement inherited description = %+v", replacement)
	}
	nonImage := registerEditorialTestMedia(t, ctx, store, site, uuid.Nil, "File", "text/plain")
	_, err = store.GetImageDescription(ctx, site, nonImage.ID)
	want(err, ErrInvalid)
	_, err = store.SetImageDescription(ctx, site, nonImage.ID, 0, description)
	want(err, ErrInvalid)
	_, err = store.GetImageDescription(ctx, site, foreignID)
	want(err, ErrNotFound)
	_, err = store.SetImageDescription(ctx, site, foreignID, 0, description)
	want(err, ErrNotFound)

	const prefix, query = "Literal%_!", "CAFE\u0301 STRASSE café"
	items, err := store.SearchAssistantMediaCandidates(ctx, site, prefix, query, "inline", false, 1)
	want(err, nil)
	if len(items) != 1 || items[0].VersionID != id || items[0].Description != description {
		t.Fatalf("eligible inline match = %+v", items)
	}
	for _, target := range []uuid.UUID{privateID, featuredID, unsupportedID, foreignID, decoy, partial, sameFile} {
		_, err := store.SearchAssistantMediaCandidate(ctx, site, target, prefix, query, "inline", false)
		want(err, ErrNotFound)
	}
	item, err := store.SearchAssistantMediaCandidate(ctx, site, privateID, prefix, query, "inline", true)
	want(err, nil)
	if item.Description != description {
		t.Fatalf("private operator match = %+v", item)
	}
	_, err = store.SearchAssistantMediaCandidate(ctx, site, id, prefix, "caf", "inline", true)
	want(err, ErrNotFound)
	_, err = store.SearchAssistantMediaCandidate(ctx, site, id, prefix, "cafe", "inline", true)
	want(err, ErrNotFound)
	item, err = store.AssistantMediaCandidate(ctx, site, id, "inline", false)
	want(err, nil)
	items, err = store.AssistantMediaCandidates(ctx, site, prefix, "inline", false, 12)
	want(err, nil)
	if item.Description != "" || len(items) != 3 {
		t.Fatalf("filename-only results = %+v / %+v", item, items)
	}
	for _, item := range items {
		if item.Description != "" {
			t.Fatalf("filename-only results exposed description = %+v", item)
		}
	}

	// Two writers with the same revision can commit only one edit.
	start := make(chan struct{})
	writes := make(chan error, 2)
	for _, text := range []string{"Mountain range", "Seaside village"} {
		go func() {
			<-start
			_, err := store.SetImageDescription(ctx, site, id, 1, text)
			writes <- err
		}()
	}
	close(start)
	first, second := <-writes, <-writes
	if !((first == nil && errors.Is(second, ErrConflict)) || (second == nil && errors.Is(first, ErrConflict))) {
		t.Fatalf("concurrent edits = %v, %v", first, second)
	}
	_, err = store.SearchAssistantMediaCandidate(ctx, site, id, prefix, query, "inline", false)
	want(err, ErrNotFound)
	current, err := store.GetImageDescription(ctx, site, id)
	want(err, nil)
	if current.Revision != 2 {
		t.Fatalf("concurrent revision = %+v", current)
	}
	_, err = store.SearchAssistantMediaCandidate(ctx, site, id, prefix, current.Description, "inline", false)
	want(err, nil)
	set(site, id, 2, "", 3)
	_, err = store.SearchAssistantMediaCandidate(ctx, site, id, prefix, current.Description, "inline", false)
	want(err, ErrNotFound)
	_, err = store.SetImageDescription(ctx, site, id, 0, description)
	want(err, ErrConflict)
	set(site, id, 3, strings.Repeat("é", MaxImageDescriptionBytes/2), 4)

	for _, bad := range []string{strings.Repeat("é", MaxImageDescriptionBytes/2+1), "control\x00", string([]byte{0xff})} {
		_, err := store.SetImageDescription(ctx, site, id, 4, bad)
		want(err, ErrInvalid)
	}
	for _, bad := range []string{strings.Repeat("é", MaxImageDescriptionQueryBytes/2+1), "one two three four five six seven eight nine", " ! ", "control\n"} {
		_, err := store.SearchAssistantMediaCandidates(ctx, site, "", bad, "inline", false, 12)
		want(err, ErrInvalid)
	}
}

func TestImageDescriptionDowngradeAndRestoreChecks(t *testing.T) {
	ctx, store, engine, dsn := contractStore(t, false)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	source, err := newCoreMigrationSource(engine)
	must(err)
	defer source.Close()
	guard := func(version uint) {
		t.Helper()
		down, _, err := source.ReadDown(version)
		must(err)
		defer down.Close()
		if engine == PostgreSQL {
			script, readErr := io.ReadAll(down)
			must(readErr)
			_, err = store.db.ExecContext(ctx, string(script))
		} else {
			err = (mysqlMigrationDriver{db: store.db, ctx: ctx}).Run(down)
		}
		if err == nil || !strings.Contains(err.Error(), "retained image descriptions require a verified pre-update backup") {
			t.Fatalf("downgrade %d returned %v", version, err)
		}
	}
	site := uuid.New()
	version := registerEditorialTestMedia(t, ctx, store, site, uuid.Nil, "Protected", "image/png")
	set := func(revision int64, text string) {
		t.Helper()
		_, err := store.SetImageDescription(ctx, site, version.ID, revision, text)
		must(err)
	}

	// Protect authored text without searchable terms as well as normal descriptions.
	set(0, "🌅")
	guard(157)
	set(1, "Café sunrise")
	must(store.VerifyContentSelections(ctx))
	args := []any{store.id(site), store.id(version.ID), []byte("café")}
	_, err = store.db.ExecContext(ctx, store.bind("DELETE FROM image_description_terms WHERE site_id=? AND version_id=? AND term=?"), args...)
	must(err)
	if err := store.VerifyContentSelections(ctx); err == nil || err.Error() != "missing image description term" {
		t.Fatalf("restore check for missing term returned %v", err)
	}
	insert := store.bind("INSERT INTO image_description_terms (site_id,version_id,term) VALUES (?,?,?)")
	_, err = store.db.ExecContext(ctx, insert, args...)
	must(err)
	_, err = store.db.ExecContext(ctx, insert, store.id(site), store.id(version.ID), []byte("Café"))
	must(err)
	if err := store.VerifyContentSelections(ctx); err == nil || err.Error() != "unexpected image description term" {
		t.Fatalf("restore check for non-normalized term returned %v", err)
	}

	set(2, "")
	must(store.VerifyContentSelections(ctx))
	migrateUpgradeFixture(t, ctx, engine, dsn, 156)
	guard(156)
	_, err = store.db.ExecContext(ctx, store.bind("DELETE FROM image_descriptions WHERE site_id=? AND version_id=?"), store.id(site), store.id(version.ID))
	must(err)
	migrateUpgradeFixture(t, ctx, engine, dsn, 155)
	migrateUpgradeFixture(t, ctx, engine, dsn, coreSchemaVersion)
	must(store.VerifyContentSelections(ctx))
}

func TestImageDescriptionSearchPlans(t *testing.T) {
	if os.Getenv("PRESSPROUT_TEST_ASSISTANT_MEDIA_SCALE") != "1" {
		t.Skip("requires the dedicated assistant media scale fixture")
	}
	ctx, store, engine, _ := contractStore(t, false)
	siteID := uuid.New()
	site := store.id(siteID)
	const count, batchSize = 25000, 500
	now, checksum := time.Now().UTC(), strings.Repeat("e", 64)
	for first := 1; first <= count; first += batchSize {
		var versions, descriptions, terms []any
		for n := first; n < first+batchSize; n++ {
			var id uuid.UUID
			binary.BigEndian.PutUint64(id[8:], uint64(n))
			version := store.id(id)
			versions = append(versions, site, version, version, checksum, 123, "image/png", "Image", now, n <= 24 || n%2 == 0)
			terms = append(terms, site, version, []byte("common"))
			description := "Common"
			if n <= 24 || n > count-24 {
				description += " rare"
				terms = append(terms, site, version, []byte("rare"))
			}
			descriptions = append(descriptions, site, version, description, 1)
		}
		_, err := store.db.ExecContext(ctx, store.bind(`INSERT INTO private_file_versions
			(site_id,version_id,file_id,checksum,byte_length,detected_type,display_name,created_at,editorial) VALUES `+
			strings.Repeat("(?,?,?,?,?,?,?,?,?),", batchSize-1)+"(?,?,?,?,?,?,?,?,?)"), versions...)
		if err != nil {
			t.Fatal(err)
		}
		_, err = store.db.ExecContext(ctx, store.bind(`INSERT INTO image_descriptions (site_id,version_id,description,revision)
			VALUES `+strings.Repeat("(?,?,?,?),", batchSize-1)+"(?,?,?,?)"), descriptions...)
		if err != nil {
			t.Fatal(err)
		}
		_, err = store.db.ExecContext(ctx, store.bind(`INSERT INTO image_description_terms (site_id,version_id,term) VALUES `+
			strings.Repeat("(?,?,?),", len(terms)/3-1)+"(?,?,?)"), terms...)
		if err != nil {
			t.Fatal(err)
		}
	}
	for _, table := range []string{"public_featured_media", "public_inline_media"} {
		_, err := store.db.ExecContext(ctx, store.bind(`INSERT INTO `+table+` (site_id,version_id,checksum,byte_length,width,height)
			SELECT site_id,version_id,checksum,123,64,48 FROM private_file_versions
			WHERE site_id=? AND (editorial=FALSE OR version_id<=?)`), site, store.id(uuid.MustParse("00000000-0000-0000-0000-000000000018")))
		if err != nil {
			t.Fatal(err)
		}
	}
	for _, table := range []string{"private_file_versions", "public_featured_media", "public_inline_media", "image_descriptions", "image_description_terms"} {
		statement := "ANALYZE "
		if engine != PostgreSQL {
			statement = "ANALYZE TABLE "
		}
		if _, err := store.db.ExecContext(ctx, statement+table); err != nil {
			t.Fatal(err)
		}
	}
	for _, placement := range []string{"featured", "inline"} {
		for _, search := range []string{"rare", "rare common", "common rare"} {
			t.Run(fmt.Sprintf("%s/%s", placement, search), func(t *testing.T) {
				query, args, err := store.assistantMediaQuery(siteID, "", search, placement, false)
				if err != nil {
					t.Fatal(err)
				}
				explain := "EXPLAIN (ANALYZE,BUFFERS) "
				if engine == MySQL {
					explain = "EXPLAIN ANALYZE "
				} else if engine == MariaDB {
					explain = "ANALYZE FORMAT=JSON "
				}
				rows, err := store.db.QueryContext(ctx, store.bind(explain+query+" ORDER BY t.version_id DESC LIMIT ?"), append(args, 12)...)
				if err != nil {
					t.Fatal(err)
				}
				defer rows.Close()
				var plan strings.Builder
				for rows.Next() {
					var line string
					if err := rows.Scan(&line); err != nil {
						t.Fatal(err)
					}
					plan.WriteString(line)
					plan.WriteByte('\n')
				}
				if err := rows.Err(); err != nil {
					t.Fatal(err)
				}
				t.Log(plan.String())
				if !strings.Contains(plan.String(), "image_description_terms_lookup_idx") {
					t.Fatal("selective term did not use the token lookup index")
				}
				items, err := store.SearchAssistantMediaCandidates(ctx, siteID, "", search, placement, false, 12)
				if err != nil || len(items) != 12 {
					t.Fatalf("scale candidates=%d err=%v", len(items), err)
				}
			})
		}
	}
	t.Run("restore verification", func(t *testing.T) {
		started := time.Now()
		if err := store.verifyImageDescriptions(ctx); err != nil {
			t.Fatal(err)
		}
		t.Logf("verified %d descriptions in %s (limit %d descriptions per page)", count, time.Since(started), verifyPageSize)

		var lastVersion uuid.UUID
		binary.BigEndian.PutUint64(lastVersion[8:], count)
		result, err := store.db.ExecContext(ctx, store.bind(
			"DELETE FROM image_description_terms WHERE site_id=? AND version_id=? AND term=?"),
			site, store.id(lastVersion), []byte("rare"))
		if err != nil {
			t.Fatal(err)
		}
		deleted, err := result.RowsAffected()
		if err != nil || deleted != 1 {
			t.Fatalf("removed %d terms from the final page: %v", deleted, err)
		}

		started = time.Now()
		if err := store.verifyImageDescriptions(ctx); err == nil || err.Error() != "missing image description term" {
			t.Fatalf("restore check for missing term on the final page returned %v", err)
		}
		t.Logf("rejected missing term on final page in %s", time.Since(started))
	})
}
