package storage

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestAssistantMediaContract(t *testing.T) {
	ctx, store, _, _ := contractStore(t, false)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	var sequence uint64
	store.newID = func() (uuid.UUID, error) {
		sequence++
		var id uuid.UUID
		binary.BigEndian.PutUint64(id[8:], sequence)
		return id, nil
	}
	site, other := uuid.New(), uuid.New()
	rendition := &FeaturedRendition{Checksum: strings.Repeat("b", 64), Size: 80, Width: 64, Height: 48, MediaType: "image/jpeg"}
	add := func(site uuid.UUID, file uuid.UUID, name, mime string, shared, featured, inline bool) PrivateFileVersion {
		t.Helper()
		version := registerEditorialTestMedia(t, ctx, store, site, file, name, mime)
		if shared {
			must(store.SetMediaEditorial(ctx, site, version.ID, true))
		}
		// An approved SVG has an SVG rendition; the assistant still skips it.
		approved := rendition
		if mime == "image/svg+xml" {
			svg := *rendition
			svg.MediaType = mime
			approved = &svg
		}
		if featured {
			must(store.SetFeaturedRendition(ctx, site, version.ID, approved))
		}
		if inline {
			must(store.SetInlineRendition(ctx, site, version.ID, approved))
		}
		return version
	}
	const prefix = "Café%_!"
	var eligible []PrivateFileVersion
	for i := 0; i < 15; i++ {
		eligible = append(eligible, add(site, uuid.Nil, fmt.Sprintf("%s choice %02d", prefix, i), []string{"image/jpeg", "image/png", "image/gif", "image/webp"}[i%4], true, true, true))
	}
	featuredOnly := add(site, uuid.Nil, prefix+" featured", "image/jpeg", true, true, false)
	inlineOnly := add(site, uuid.Nil, prefix+" inline", "image/png", true, false, true)
	var private PrivateFileVersion
	for i := 0; i < 30; i++ {
		private = add(site, uuid.Nil, fmt.Sprintf("%s private %02d", prefix, i), "image/png", false, true, true)
	}
	var unready PrivateFileVersion
	for i := 0; i < 30; i++ {
		unready = add(site, uuid.Nil, fmt.Sprintf("%s unready %02d", prefix, i), "image/png", true, false, false)
	}
	for i, mime := range []string{"image/svg+xml", "image/avif", "image/PNG", "image/jpeg; charset=binary"} {
		add(site, uuid.Nil, fmt.Sprintf("%s unsupported %d", prefix, i), mime, true, true, true)
	}
	foreign := add(other, uuid.Nil, prefix+" foreign", "image/jpeg", true, true, true)
	decoy := add(site, uuid.Nil, "CaféXY! wildcard-decoy", "image/jpeg", true, true, true)
	page := func(prefix, placement string, includePrivate bool, limit int) []AssistantImage {
		t.Helper()
		rows, err := store.AssistantMediaCandidates(ctx, site, prefix, placement, includePrivate, limit)
		must(err)
		return rows
	}
	ids := func(rows []AssistantImage) []uuid.UUID {
		out := make([]uuid.UUID, len(rows))
		for i, row := range rows {
			out[i] = row.VersionID
		}
		return out
	}
	get := func(id uuid.UUID, placement string, includePrivate bool) AssistantImage {
		t.Helper()
		row, err := store.AssistantMediaCandidate(ctx, site, id, placement, includePrivate)
		must(err)
		return row
	}
	missing := func(id uuid.UUID, placement string, includePrivate bool) {
		t.Helper()
		if _, err := store.AssistantMediaCandidate(ctx, site, id, placement, includePrivate); !errors.Is(err, ErrNotFound) {
			t.Fatalf("ineligible exact version returned: %v", err)
		}
	}
	before, err := store.MediaVersions(ctx, site, uuid.Nil, uuid.Nil, 100)
	must(err)
	latest := eligible[len(eligible)-1]
	if got := ids(page(prefix, "featured", false, 2)); !slices.Equal(got, []uuid.UUID{featuredOnly.ID, latest.ID}) {
		t.Fatalf("featured eligibility was applied after limit: %v", got)
	}
	if got := ids(page(prefix, "inline", false, 2)); !slices.Equal(got, []uuid.UUID{inlineOnly.ID, latest.ID}) {
		t.Fatalf("inline eligibility was applied after limit: %v", got)
	}
	for _, placement := range []string{"featured", "inline"} {
		if got := page(prefix, placement, true, 1); len(got) != 1 || got[0].VersionID != private.ID {
			t.Fatal("operator candidates lost private ready images")
		}
		rows := page(prefix, placement, false, 12)
		if len(rows) != 12 || !reflect.DeepEqual(rows, page(prefix, placement, false, 12)) {
			t.Fatal("candidate list was not stable and bounded")
		}
		for i, row := range rows {
			if i > 0 && bytes.Compare(rows[i-1].VersionID[:], row.VersionID[:]) <= 0 {
				t.Fatal("candidates were not descending immutable IDs")
			}
			allowed := row.VersionID == featuredOnly.ID && placement == "featured" || row.VersionID == inlineOnly.ID && placement == "inline"
			for _, image := range eligible {
				if row.VersionID == image.ID {
					allowed = true
				}
			}
			if !allowed {
				t.Fatal("candidate bypassed visibility, exact MIME set or placement approval")
			}
		}
		missing(private.ID, placement, false)
		missing(unready.ID, placement, true)
		missing(foreign.ID, placement, true)
		missing(uuid.New(), placement, true)
		if row := get(private.ID, placement, true); row.VersionID != private.ID || row.Name != private.Name {
			t.Fatal("operator exact check changed metadata")
		}
	}
	missing(featuredOnly.ID, "inline", true)
	missing(inlineOnly.ID, "featured", true)
	if row := get(featuredOnly.ID, "featured", false); row.VersionID != featuredOnly.ID || row.Name != featuredOnly.Name {
		t.Fatal("featured-only readiness was mislabeled")
	}
	if row := get(inlineOnly.ID, "inline", false); row.VersionID != inlineOnly.ID || row.Name != inlineOnly.Name {
		t.Fatal("inline-only readiness was mislabeled")
	}
	if len(page(prefix+" featured", "featured", false, 12)) != 1 || len(page("café%_!", "featured", false, 12)) != 0 {
		t.Fatal("literal prefix semantics changed")
	}
	for _, row := range page(prefix, "featured", true, 12) {
		if row.VersionID == decoy.ID {
			t.Fatal("SQL wildcard characters were interpreted")
		}
	}
	// Ordinary picker endpoints now expose both independent readiness flags.
	summaries, err := store.EditorialMediaSummaries(ctx, site, []uuid.UUID{featuredOnly.ID, inlineOnly.ID}, false)
	must(err)
	if len(summaries) != 2 || summaries[0].VersionID != inlineOnly.ID || summaries[0].FeaturedRendition || !summaries[0].InlineRendition || !summaries[1].FeaturedRendition || summaries[1].InlineRendition {
		t.Fatal("ordinary summary readiness was not independent")
	}
	after, err := store.MediaVersions(ctx, site, uuid.Nil, uuid.Nil, 100)
	must(err)
	if !reflect.DeepEqual(before, after) {
		t.Fatal("candidate reads changed media state")
	}
	must(store.SetMediaEditorial(ctx, site, featuredOnly.ID, false))
	missing(featuredOnly.ID, "featured", false)
	get(featuredOnly.ID, "featured", true)
	must(store.SetMediaEditorial(ctx, site, featuredOnly.ID, true))
	get(featuredOnly.ID, "featured", false)
	must(store.SetFeaturedRendition(ctx, site, latest.ID, nil))
	missing(latest.ID, "featured", true)
	get(latest.ID, "inline", false)
	must(store.SetInlineRendition(ctx, site, latest.ID, nil))
	missing(latest.ID, "inline", true)
	replacement := add(site, latest.FileID, prefix+" replacement", "image/png", true, true, true)
	get(replacement.ID, "featured", false)
	missing(latest.ID, "featured", false)
	for _, bad := range []struct {
		prefix, placement string
		limit             int
	}{{"", "featured", 0}, {"", "featured", 13}, {"", "gallery", 1}, {"bad/path", "inline", 1}} {
		if _, err := store.AssistantMediaCandidates(ctx, site, bad.prefix, bad.placement, false, bad.limit); !errors.Is(err, ErrInvalid) {
			t.Fatal("invalid assistant candidate arguments accepted")
		}
	}
	if _, err := store.AssistantMediaCandidates(ctx, uuid.Nil, "", "inline", true, 1); !errors.Is(err, ErrInvalid) {
		t.Fatal("nil candidate site accepted")
	}
	if _, err := store.AssistantMediaCandidate(ctx, site, uuid.Nil, "inline", true); !errors.Is(err, ErrInvalid) {
		t.Fatal("nil immutable candidate accepted")
	}
}

// Opt-in plans use a skewed library: newer shared images are unready, while
// newer ready images are private. This catches plans hidden by tiny fixtures.
func TestAssistantMediaCandidatePlans(t *testing.T) {
	if os.Getenv("PRESSPROUT_TEST_ASSISTANT_MEDIA_SCALE") != "1" {
		t.Skip("requires the dedicated assistant media scale fixture")
	}
	ctx, store, engine, _ := contractStore(t, false)
	site := uuid.New()
	now := time.Now().UTC()
	checksum := strings.Repeat("e", 64)
	const count = 25000
	for first := 1; first <= count; first += 500 {
		var values []string
		var args []any
		for n := first; n < first+500 && n <= count; n++ {
			var id uuid.UUID
			binary.BigEndian.PutUint64(id[8:], uint64(n))
			shared := n <= 24 || n%2 == 0
			name := fmt.Sprintf("Noise %06d", n)
			if n <= 24 {
				name = fmt.Sprintf("Eligible%%_! %02d", n)
			}
			values = append(values, "(?,?,?,?,?,?,?,?,?)")
			args = append(args, store.id(site), store.id(id), store.id(id), checksum, 123, "image/png", name, now, shared)
		}
		_, err := store.db.ExecContext(ctx, store.bind(`INSERT INTO private_file_versions(site_id,version_id,file_id,checksum,byte_length,detected_type,display_name,created_at,editorial) VALUES `+strings.Join(values, ",")), args...)
		if err != nil {
			t.Fatal(err)
		}
	}
	for _, table := range []string{"public_featured_media", "public_inline_media"} {
		_, err := store.db.ExecContext(ctx, store.bind(`INSERT INTO `+table+`(site_id,version_id,checksum,byte_length,width,height) SELECT site_id,version_id,checksum,123,64,48 FROM private_file_versions WHERE site_id=? AND (editorial=FALSE OR display_name LIKE 'Eligible%')`), store.id(site))
		if err != nil {
			t.Fatal(err)
		}
	}
	for _, table := range []string{"private_file_versions", "public_featured_media", "public_inline_media"} {
		statement := "ANALYZE " + table
		if engine != PostgreSQL {
			statement = "ANALYZE TABLE " + table
		}
		if _, err := store.db.ExecContext(ctx, statement); err != nil {
			t.Fatal(err)
		}
	}
	for _, placement := range []string{"featured", "inline"} {
		for _, scenario := range []struct {
			name, prefix string
			private      bool
		}{{name: "shared"}, {name: "operator", private: true}, {name: "literal prefix", prefix: "Eligible%_!"}} {
			query, err := assistantMediaSelect(site, placement, scenario.private)
			if err != nil {
				t.Fatal(err)
			}
			args := []any{store.id(site)}
			if scenario.prefix != "" {
				query += " AND v.display_name LIKE ? ESCAPE '!'"
				args = append(args, literalMediaPrefix(scenario.prefix))
			}
			query += " ORDER BY r.version_id DESC LIMIT ?"
			args = append(args, 12)
			prefix := "EXPLAIN (ANALYZE,BUFFERS) "
			if engine == MySQL {
				prefix = "EXPLAIN ANALYZE "
			} else if engine == MariaDB {
				prefix = "ANALYZE FORMAT=JSON "
			}
			rows, err := store.db.QueryContext(ctx, store.bind(prefix+query), args...)
			if err != nil {
				t.Fatal(err)
			}
			t.Logf("%s %s (%d library versions):", placement, scenario.name, count)
			for rows.Next() {
				var line string
				if err := rows.Scan(&line); err != nil {
					t.Fatal(err)
				}
				t.Log(line)
			}
			if err := rows.Err(); err != nil {
				t.Fatal(err)
			}
			rows.Close()
			candidates, err := store.AssistantMediaCandidates(ctx, site, scenario.prefix, placement, scenario.private, 12)
			if err != nil || len(candidates) != 12 {
				t.Fatalf("scale candidates=%d err=%v", len(candidates), err)
			}
		}
	}
}
