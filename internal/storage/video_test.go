package storage

import (
	"encoding/json"
	"errors"
	"io"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/content"
	"github.com/RCooLeR/Pressprout/internal/mp4"
)

func TestVideoFieldPolicy(t *testing.T) {
	parent, field, article, id := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	container := FieldDefinition{ID: parent, Kind: "container", Public: true, Layout: "layout"}
	video := FieldDefinition{ID: field, ParentID: parent, Key: "film", Kind: "reference", ReferenceEditor: "video", Public: true}
	retained := []FieldDefinition{container, video}
	if !visibleThemeFields(retained, retained)[field].Public {
		t.Fatal("a public video field is hidden")
	}
	for _, change := range []func([]FieldDefinition){
		func(f []FieldDefinition) { f[0].Public = false },
		func(f []FieldDefinition) { f[1].Public = false },
		func(f []FieldDefinition) { f[1].ReferenceEditor = "file" },
		func(f []FieldDefinition) { f[1].ParentID = uuid.Nil },
	} {
		other := []FieldDefinition{container, video}
		change(other)
		if visibleThemeFields(retained, other)[field].Public || visibleThemeFields(other, retained)[field].Public {
			t.Fatal("private or incompatible prior policy exposed an MP4")
		}
	}
	video.ParentID = uuid.Nil
	value := FieldValue{ID: uuid.New(), FieldID: field, Reference: &id, State: "scalar", Kind: "reference"}
	visible := map[uuid.UUID]FieldDefinition{field: video}
	film := content.BlockVideo{URL: content.VideoPath(article, id), Width: 1620, Height: 1080}
	projected := projectThemeFields(visible, []FieldValue{value}, themeReferences{videos: map[uuid.UUID]content.BlockVideo{id: film}})
	if !reflect.DeepEqual(projected["film"].Value, film) {
		t.Fatal(projected)
	}
	projected.SetGalleryDelivery(func(url string) string { return "/preview/" + url })
	if len(projected) != 0 || len(projectThemeFields(visible, []FieldValue{value}, themeReferences{})) != 0 {
		t.Fatal("player shown in a preview or without playback permission")
	}
}

func TestVideoCompanionsNormalized(t *testing.T) {
	id := uuid.New()
	got, err := VideoCompanions{Subtitles: []VideoSubtitles{{id, "uk", " Українська ", "subtitles"}, {id, "EN-gb", "English", "subtitles"}}}.Normalized()
	if err != nil || !reflect.DeepEqual(got.Subtitles, []VideoSubtitles{{id, "en-GB", "English", "subtitles"}, {id, "uk", "Українська", "subtitles"}}) {
		t.Fatalf("%+v %v", got, err)
	}
	if empty, err := (VideoCompanions{}).Normalized(); err != nil || empty.Subtitles == nil {
		t.Fatalf("an empty list must encode as []: %+v %v", empty, err)
	}
	none := uuid.Nil
	for name, invalid := range map[string]VideoCompanions{
		"empty poster ID":    {PosterVersionID: &none},
		"empty file ID":      {Subtitles: []VideoSubtitles{{uuid.Nil, "uk", "a", "subtitles"}}},
		"no language":        {Subtitles: []VideoSubtitles{{id, "", "a", "subtitles"}}},
		"bad language":       {Subtitles: []VideoSubtitles{{id, "not a language", "a", "subtitles"}}},
		"repeated language":  {Subtitles: []VideoSubtitles{{id, "uk", "a", "subtitles"}, {id, "UK", "b", "subtitles"}}},
		"blank label":        {Subtitles: []VideoSubtitles{{id, "uk", "  ", "subtitles"}}},
		"control character":  {Subtitles: []VideoSubtitles{{id, "uk", "a\nb", "subtitles"}}},
		"long label":         {Subtitles: []VideoSubtitles{{id, "uk", strings.Repeat("ї", MaxVideoLabel+1), "subtitles"}}},
		"too many languages": {Subtitles: make([]VideoSubtitles, MaxVideoSubtitles+1)},
	} {
		if _, err := invalid.Normalized(); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// Playback needs three things at once: an approved MP4, a current publication
// that selects it, and a public field. Posters and subtitles follow the video.
func TestPublicVideoContract(t *testing.T) {
	ctx, s, engine, dsn := contractStore(t, false)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	field, attachment := uuid.New(), uuid.New()
	must(s.ProvisionType(ctx, TypeDefinition{SiteID: contractSite, TypeID: contractType, Namespace: "contract", Key: "movie",
		Label: "Movie", Fields: []FieldDefinition{
			{ID: field, Key: "film", Kind: "reference", ReferenceEditor: "video", Public: true},
			{ID: attachment, Key: "source", Kind: "reference", ReferenceEditor: "file", Public: true},
		}}))
	register := func(file uuid.UUID, name, kind string) PrivateFileVersion {
		t.Helper()
		return registerEditorialTestMedia(t, ctx, s, contractSite, file, name, kind)
	}
	obsolete := register(uuid.Nil, "outtake.mp4", mp4.MediaType)
	film := register(obsolete.FileID, "film.mp4", mp4.MediaType)
	newer := register(film.FileID, "film-2.mp4", mp4.MediaType)
	renamed := register(uuid.Nil, "notes.mp4", "text/plain; charset=utf-8")
	poster := register(uuid.Nil, "poster.png", "image/png")
	english, ukrainian := register(uuid.Nil, "en.vtt", SubtitlesMediaType), register(uuid.Nil, "uk.vtt", SubtitlesMediaType)
	header := &PublicVideo{Width: 1620, Height: 1080, DurationMS: 849000}

	if err := s.SetPublicVideo(ctx, contractSite, renamed.ID, header); !errors.Is(err, ErrInvalid) {
		t.Fatalf("a renamed text file became a video: %v", err)
	}
	if err := s.SetPublicVideo(ctx, uuid.New(), film.ID, header); !errors.Is(err, ErrNotFound) {
		t.Fatalf("another site approved the video: %v", err)
	}
	if err := s.SetPublicVideo(ctx, contractSite, film.ID, &PublicVideo{Width: 1, Height: 1}); !errors.Is(err, ErrInvalid) {
		t.Fatal(err)
	}
	must(s.SetMediaEditorial(ctx, contractSite, film.ID, true))
	picks := func(want int) {
		t.Helper()
		list, err := s.EditorialMediaVersions(ctx, contractSite, uuid.Nil, 10, "", "video", false)
		if err != nil || len(list) != want || want == 1 && (list[0].VersionID != film.ID || !list[0].PublicVideo) {
			t.Fatalf("MP4 picker %v: %v", list, err)
		}
	}
	picks(0)
	must(s.SetPublicVideo(ctx, contractSite, film.ID, header))
	must(s.SetPublicVideo(ctx, contractSite, film.ID, header))
	must(s.SetPublicVideo(ctx, contractSite, newer.ID, header))
	picks(1)

	// The poster reuses the inline image approval; subtitles must be WebVTT.
	set := func(posterID *uuid.UUID, tracks ...VideoSubtitles) error {
		return s.SetVideoCompanions(ctx, contractSite, film.ID, VideoCompanions{PosterVersionID: posterID, Subtitles: tracks})
	}
	if err := set(&poster.ID); !errors.Is(err, ErrVideoPoster) {
		t.Fatalf("unapproved poster: %v", err)
	}
	rendition := FeaturedRendition{Checksum: strings.Repeat("b", 64), Size: 99, Width: 1280, Height: 853, MediaType: content.JPEGRendition}
	must(s.SetInlineRendition(ctx, contractSite, poster.ID, &rendition))
	if err := set(&poster.ID, VideoSubtitles{renamed.ID, "en", "English", "subtitles"}); !errors.Is(err, ErrVideoSubtitles) {
		t.Fatalf("text file accepted as subtitles: %v", err)
	}
	if err := set(nil, VideoSubtitles{uuid.New(), "en", "English", "subtitles"}); !errors.Is(err, ErrVideoSubtitles) {
		t.Fatalf("unknown subtitle file: %v", err)
	}
	if err := s.SetVideoCompanions(ctx, contractSite, poster.ID, VideoCompanions{}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("companions set on an image: %v", err)
	}
	tracks := []VideoSubtitles{{english.ID, "en", "English", "subtitles"}, {ukrainian.ID, "uk", "Українська", "subtitles"}}
	must(set(&poster.ID, tracks[0], VideoSubtitles{english.ID, "en", "English CC", "captions"}))
	both, err := s.VideoCompanions(ctx, contractSite, film.ID)
	if err != nil || len(both.Subtitles) != 2 || both.Subtitles[0].Kind != "captions" || both.Subtitles[1].Kind != "subtitles" {
		t.Fatalf("same-language captions lost: %+v %v", both, err)
	}
	must(set(&poster.ID, tracks...))
	saved, err := s.VideoCompanions(ctx, contractSite, film.ID)
	if err != nil || saved.PosterVersionID == nil || *saved.PosterVersionID != poster.ID || !reflect.DeepEqual(saved.Subtitles, tracks) {
		t.Fatalf("companions %+v %v", saved, err)
	}

	input := CreateDraftInput{SiteID: contractSite, TypeID: contractType, ContentID: contractContent,
		OwnerID: contractActor, EditorID: contractActor, Locale: "uk", Title: "Film", Slug: "film", Body: json.RawMessage(`[]`),
		Values: []FieldValue{{ID: uuid.New(), FieldID: field, State: "scalar", Kind: "reference", Reference: &renamed.ID},
			{ID: uuid.New(), FieldID: attachment, Ordinal: 1, State: "scalar", Kind: "reference", Reference: &newer.ID}}}
	if _, err := s.CreateDraft(ctx, input); !errors.Is(err, ErrMediaReferenceUnavailable) {
		t.Fatalf("draft selected a file that is not an MP4: %v", err)
	}
	input.Values[0].Reference = &film.ID
	draft, err := s.CreateDraft(ctx, input)
	must(err)
	check := func(host, version uuid.UUID, want error) {
		t.Helper()
		file, err := s.PublishedVideo(ctx, contractSite, host, contractContent, version)
		if !errors.Is(err, want) || err == nil && (file.ContentType != mp4.MediaType || file.Size != 123) {
			t.Fatalf("got %+v %v, want %v", file, err, want)
		}
	}
	companions := func(want error) {
		t.Helper()
		got, err := s.PublishedVideoPoster(ctx, contractSite, contractHost, contractContent, film.ID, poster.ID)
		if !errors.Is(err, want) || err == nil && got != rendition {
			t.Fatalf("poster %+v %v, want %v", got, err, want)
		}
		file, err := s.PublishedVideoSubtitles(ctx, contractSite, contractHost, contractContent, film.ID, ukrainian.ID)
		if !errors.Is(err, want) || err == nil && file.ContentType != SubtitlesMediaType {
			t.Fatalf("subtitles %+v %v, want %v", file, err, want)
		}
	}
	check(contractHost, film.ID, ErrNotFound)
	companions(ErrNotFound)
	change := PublicationChange{SiteID: contractSite, ContentID: contractContent, ActorID: contractActor, ExpectedVersion: draft.Version}
	_, err = s.Publish(ctx, PublishInput{PublicationChange: change, HostID: contractHost, Revision: draft.Revision, Path: "/uk/film", Visibility: "public"})
	must(err)
	check(contractHost, film.ID, nil)
	check(uuid.New(), film.ID, ErrNotFound)
	// The page also references this approved MP4, but in a plain file field.
	check(contractHost, newer.ID, ErrNotFound)
	companions(nil)
	if _, err := s.PublishedVideoSubtitles(ctx, contractSite, contractHost, contractContent, film.ID, poster.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("poster original served as subtitles: %v", err)
	}
	if _, err := s.PublishedVideoPoster(ctx, contractSite, contractHost, contractContent, film.ID, english.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("subtitles served as a poster: %v", err)
	}

	if err := s.RetireMediaVersion(ctx, contractSite, film.FileID, newer.ID, true); !errors.Is(err, ErrMediaInUse) {
		t.Fatalf("retire newest video: %v", err)
	}
	must(s.RetireMediaVersion(ctx, contractSite, film.FileID, obsolete.ID, false))
	must(s.RetireMediaVersion(ctx, contractSite, film.FileID, obsolete.ID, true))
	if _, err := s.PrivateFileBlob(ctx, contractSite, obsolete.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("obsolete video still available: %v", err)
	}
	check(contractHost, film.ID, nil)

	// Every change reaches cached pages through the settings generation.
	var generation int64
	page := func(changed bool, want any) {
		t.Helper()
		gate, page, err := s.ReadPublicRender(ctx, contractSite, contractHost, "/uk/film")
		must(err)
		if (gate.SettingsGeneration != generation) != changed {
			t.Fatalf("settings generation %d after %d, want a change: %v", gate.SettingsGeneration, generation, changed)
		}
		generation = gate.SettingsGeneration
		var got any
		if shown := page.Fields["film"]; shown != nil {
			got = shown.Value
		}
		if !reflect.DeepEqual(got, want) || page.Fields["source"] != nil {
			t.Fatalf("page fields %+v, want %+v", page.Fields, want)
		}
	}
	shown := content.BlockVideo{URL: content.VideoPath(contractContent, film.ID), Width: 1620, Height: 1080, Duration: 849 * time.Second,
		PosterURL: content.VideoPosterPath(contractContent, film.ID, poster.ID, content.JPEGRendition),
		Subtitles: []content.VideoSubtitles{ // The page's own language comes first.
			{Kind: "subtitles", URL: content.VideoSubtitlesPath(contractContent, film.ID, ukrainian.ID), Locale: "uk", Label: "Українська"},
			{Kind: "subtitles", URL: content.VideoSubtitlesPath(contractContent, film.ID, english.ID), Locale: "en", Label: "English"},
		}}
	page(true, shown)
	must(set(&poster.ID, tracks...))
	page(false, shown)
	must(s.SetInlineRendition(ctx, contractSite, poster.ID, nil))
	bare := shown
	bare.PosterURL = ""
	page(true, bare)
	if _, err := s.PublishedVideoPoster(ctx, contractSite, contractHost, contractContent, film.ID, poster.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("withdrawn poster image: %v", err)
	}
	must(s.SetInlineRendition(ctx, contractSite, poster.ID, &rendition))
	page(true, shown)

	// The library knows where the video is used and what it uses.
	uses, err := s.ReferenceUsage(ctx, ReferenceUsageQuery{Scope: EditorialScope{SiteID: contractSite, Reach: EverythingReach()}, Kind: "media", Stage: "public", TargetID: film.ID, Limit: 10})
	if err != nil || len(uses) != 1 || uses[0].ContentID != contractContent || uses[0].FieldKey != "film" {
		t.Fatalf("video usage %+v %v", uses, err)
	}
	library, err := s.MediaLibrary(ctx, MediaLibraryQuery{SiteID: contractSite, Limit: 50})
	must(err)
	attached := map[uuid.UUID]bool{}
	for _, item := range library {
		attached[item.ID] = item.Attached
	}
	if !attached[film.ID] || !attached[poster.ID] || !attached[english.ID] || attached[renamed.ID] {
		t.Fatalf("attached %+v", attached)
	}
	for _, file := range []PrivateFileVersion{film, poster, english} {
		if err := s.DeleteMediaFile(ctx, contractSite, file.FileID); !errors.Is(err, ErrMediaInUse) {
			t.Fatalf("deleted %s while in use: %v", file.Name, err)
		}
	}

	// Withdrawing the permission stops playback at once; the draft stays editable.
	must(s.SetPublicVideo(ctx, contractSite, film.ID, nil))
	check(contractHost, film.ID, ErrNotFound)
	companions(ErrNotFound)
	picks(0)
	page(true, nil)
	must(s.SetPublicVideo(ctx, contractSite, film.ID, nil))
	page(false, nil)
	version := func() (current int64) {
		t.Helper()
		must(s.db.QueryRowContext(ctx, s.bind("SELECT concurrency_version FROM content_items WHERE content_id=?"), s.id(contractContent)).Scan(&current))
		return current
	}
	_, err = s.SaveDraft(ctx, SaveDraftInput{ContentID: contractContent, TypeID: contractType, EditorID: contractActor, ExpectedVersion: version(),
		Title: "Film", Slug: "film", Body: input.Body, Values: input.Values})
	must(err)
	must(s.SetPublicVideo(ctx, contractSite, film.ID, header))
	check(contractHost, film.ID, nil)
	companions(nil)
	change.ExpectedVersion = version()
	must(s.Unpublish(ctx, change))
	check(contractHost, film.ID, ErrNotFound)
	companions(ErrNotFound)

	if err := s.RetireMediaVersion(ctx, contractSite, film.FileID, film.ID, true); !errors.Is(err, ErrMediaInUse) {
		t.Fatalf("retire unpublished video retained by revisions: %v", err)
	}

	// Deleting an unused video releases its poster and subtitles.
	spare := register(uuid.Nil, "spare.mp4", mp4.MediaType)
	captions := register(uuid.Nil, "spare.vtt", SubtitlesMediaType)
	must(s.SetPublicVideo(ctx, contractSite, spare.ID, header))
	must(s.SetVideoCompanions(ctx, contractSite, spare.ID, VideoCompanions{Subtitles: []VideoSubtitles{{captions.ID, "uk", "Українська", "subtitles"}}}))
	if err := s.DeleteMediaFile(ctx, contractSite, captions.FileID); !errors.Is(err, ErrMediaInUse) {
		t.Fatal(err)
	}
	must(s.DeleteMediaFile(ctx, contractSite, spare.FileID))
	must(s.DeleteMediaFile(ctx, contractSite, captions.FileID))

	// An older binary knows neither table, so a downgrade refuses while they hold choices.
	source, err := newCoreMigrationSource(engine)
	must(err)
	defer source.Close()
	run := func(version uint, read func(uint) (io.ReadCloser, string, error)) error {
		t.Helper()
		body, _, err := read(version)
		must(err)
		defer body.Close()
		statement, err := io.ReadAll(body)
		must(err)
		if engine != PostgreSQL && strings.HasPrefix(string(statement), "-- require") {
			return (mysqlMigrationDriver{db: s.db, ctx: ctx}).Run(strings.NewReader(string(statement)))
		}
		_, err = s.db.ExecContext(ctx, string(statement))
		return err
	}
	// Recreate the actual predecessor, including columns added after video.
	for v := uint(coreSchemaVersion); v > 365; v-- {
		must(run(v, source.ReadDown))
	}
	if err := run(365, source.ReadDown); err == nil || !strings.Contains(err.Error(), "remove video posters and subtitles") {
		t.Fatalf("companions dropped while in use: %v", err)
	}
	// At schema 365, later garden columns are absent; use the historical SQL
	// representation rather than the current companion mutation API.
	_, err = s.db.ExecContext(ctx, s.bind("DELETE FROM video_companions WHERE site_id=?"), s.id(contractSite))
	must(err)
	must(run(365, source.ReadDown))
	if err := run(364, source.ReadDown); err == nil || !strings.Contains(err.Error(), "withdraw public video playback") {
		t.Fatalf("permissions dropped while in use: %v", err)
	}
	for _, id := range []uuid.UUID{film.ID, newer.ID} {
		_, err := s.db.ExecContext(ctx, s.bind("DELETE FROM public_video_media WHERE site_id=? AND version_id=?"), s.id(contractSite), s.id(id))
		must(err)
	}
	must(run(364, source.ReadDown))

	// The ordinary upgrade from the previous schema starts with no permissions.
	_, err = s.db.ExecContext(ctx, "UPDATE schema_migrations SET version=363")
	must(err)
	must(Migrate(ctx, engine, dsn))
	must(s.CheckSchema(ctx))
	picks(0)
	must(s.SetPublicVideo(ctx, contractSite, film.ID, header))
	must(set(&poster.ID, tracks...))
	picks(1)
	change.ExpectedVersion = version()
	_, err = s.Publish(ctx, PublishInput{PublicationChange: change, HostID: contractHost, Revision: draft.Revision, Path: "/uk/film", Visibility: "public"})
	must(err)
	companions(nil)
}

// TestPublicVideoRestored checks the state TestPublicVideoContract leaves in a
// natively dumped and restored database.
func TestPublicVideoRestored(t *testing.T) {
	ctx, s, _, _ := contractStore(t, true)
	library, err := s.MediaLibrary(ctx, MediaLibraryQuery{SiteID: contractSite, Limit: 50})
	if err != nil {
		t.Fatal(err)
	}
	files := map[string]MediaLibraryItem{}
	for _, item := range library {
		files[item.Name] = item
	}
	film, poster, ukrainian := files["film.mp4"], files["poster.png"], files["uk.vtt"]
	if !film.PublicVideo || !film.Attached || !poster.Attached || files["film-2.mp4"].PublicVideo {
		t.Fatalf("restored library %+v", files)
	}
	_, page, err := s.ReadPublicRender(ctx, contractSite, contractHost, "/uk/film")
	if err != nil {
		t.Fatal(err)
	}
	video, ok := page.Fields["film"].Value.(content.BlockVideo)
	if !ok || video.Width != 1620 || video.Height != 1080 || video.Duration != 849*time.Second || len(video.Subtitles) != 2 ||
		video.PosterURL != content.VideoPosterPath(contractContent, film.ID, poster.ID, content.JPEGRendition) {
		t.Fatalf("restored video %+v", video)
	}
	if _, err := s.PublishedVideo(ctx, contractSite, contractHost, contractContent, film.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.PublishedVideoSubtitles(ctx, contractSite, contractHost, contractContent, film.ID, ukrainian.ID); err != nil {
		t.Fatal(err)
	}
}
