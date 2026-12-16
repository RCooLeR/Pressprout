package app

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"encoding/json/jsontext"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/storage"
	"github.com/google/uuid"
)

func TestContentSyndicationCLIContract(t *testing.T) {
	engine := storage.Engine(os.Getenv("PRESSPROUT_TEST_ENGINE"))
	sourceDSN, destinationDSN := os.Getenv("PRESSPROUT_TEST_DSN"), os.Getenv("PRESSPROUT_TEST_DESTINATION_DSN")
	if os.Getenv("PRESSPROUT_TEST_DISPOSABLE") != "1" || engine == "" || sourceDSN == "" || destinationDSN == "" || sourceDSN == destinationDSN {
		t.Skip("syndication requires two distinct disposable databases")
	}
	ctx := t.Context()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	type installation struct {
		site, kind, actor, host uuid.UUID
		store                   *storage.Store
		credential, password    string
	}
	root := t.TempDir()
	field, imageField := uuid.New(), uuid.New()
	open := func(name, dsn string) installation {
		t.Helper()
		db := installation{site: uuid.New(), kind: uuid.New(), host: uuid.New(), password: uuid.NewString(), credential: filepath.Join(root, name+".dsn")}
		must(storage.Migrate(ctx, engine, dsn))
		var err error
		db.store, err = storage.Open(ctx, engine, dsn)
		must(err)
		t.Cleanup(func() { _ = db.store.Close() })
		db.actor, err = access.New(db.store).CreateUser(ctx, db.site, "syndication-admin", db.password, access.Admin, "", true)
		must(err)
		must(db.store.ProvisionType(ctx, storage.TypeDefinition{SiteID: db.site, TypeID: db.kind, Key: "product", Namespace: "syndication", Label: "Product",
			Fields: []storage.FieldDefinition{
				{ID: field, Key: "related", Kind: "reference", ReferenceEditor: "article"},
				{ID: imageField, Key: "gallery_image", Kind: "reference", ReferenceEditor: "image"},
			}}))
		must(os.WriteFile(db.credential, []byte(dsn), 0o600))
		return db
	}
	source, dest := open("source", sourceDSN), open("destination", destinationDSN)
	create := func(db installation, locale string) storage.Snapshot {
		t.Helper()
		out, err := db.store.CreateDraft(ctx, storage.CreateDraftInput{SiteID: db.site, TypeID: db.kind, OwnerID: db.actor, EditorID: db.actor,
			Locale: locale, Title: "Original title", Slug: "original", Body: []byte("[]")})
		must(err)
		return out
	}
	sourceArticle, targetArticle := create(source, "en"), create(dest, "uk")
	sourceRelated, destRelated := create(source, "en"), create(dest, "uk")
	registerImage := func(db installation, mime string) uuid.UUID {
		image, err := db.store.RegisterPrivateFileVersion(ctx, db.site, storage.PrivateFileVersion{
			Checksum: strings.Repeat("a", 64), Size: 128, ContentType: mime, Name: "fixture",
		})
		must(err)
		return image.ID
	}
	sourceImage, destImage := registerImage(source, "image/png"), registerImage(dest, "image/jpeg")
	notImage := registerImage(dest, "application/pdf")
	blockID, valueID, imageValueID := uuid.New(), uuid.New(), uuid.New()
	sourceSelectedImage := sourceImage
	mappings := storage.ContentPromotionMappings{Articles: map[uuid.UUID]uuid.UUID{sourceRelated.ContentID: destRelated.ContentID},
		Media: map[uuid.UUID]uuid.UUID{sourceImage: destImage}}
	save := func(db installation, id uuid.UUID, title, slug string) storage.Snapshot {
		t.Helper()
		status, err := db.store.ContentStatus(ctx, db.site, id)
		must(err)
		related, image := sourceRelated.ContentID, sourceSelectedImage
		if db.site == dest.site {
			related, image = destRelated.ContentID, destImage
		}
		body := []byte(`{"format":"pressprout.blocks","version":1,"blocks":[{"id":"` + blockID.String() +
			`","type":"core.image","version":1,"attrs":{"version_id":"` + image.String() + `","alt":"Product image","caption":""}}]}`)
		draft, err := db.store.SaveDraft(ctx, storage.SaveDraftInput{TypeID: db.kind, ContentID: id, EditorID: db.actor, ExpectedVersion: status.Version,
			Title: title, Slug: slug, Body: body, Values: []storage.FieldValue{
				{ID: valueID, FieldID: field, Kind: "reference", State: "scalar", Reference: &related},
				{ID: imageValueID, FieldID: imageField, Ordinal: 1, Kind: "reference", State: "scalar", Reference: &image},
			}})
		must(err)
		return draft
	}
	publish := func(db installation, draft storage.Snapshot, path string) storage.PublishedItem {
		t.Helper()
		out, err := db.store.Publish(ctx, storage.PublishInput{PublicationChange: storage.PublicationChange{SiteID: db.site, ContentID: draft.ContentID,
			ActorID: db.actor, ExpectedVersion: draft.Version}, HostID: db.host, Revision: draft.Revision, Path: path, Visibility: "public"})
		must(err)
		return out
	}
	runCLI := func(db installation, mode string, args ...string) ([]byte, error) {
		prefix := []string{"pressprout", "--engine", string(engine), "--dsn-file", db.credential, "content", "syndication", mode}
		if mode != "keygen" {
			prefix = append(prefix, "--site-id", db.site.String(), "--actor-id", db.actor.String())
		}
		var output bytes.Buffer
		err := Run(ctx, append(prefix, args...), &output)
		return output.Bytes(), err
	}
	run := func(db installation, mode string, args ...string) []byte {
		t.Helper()
		raw, err := runCLI(db, mode, args...)
		must(err)
		return raw
	}
	sourcePath, targetPath := "/en/original", "/uk/original"
	sourceArticle = save(source, sourceArticle.ContentID, sourceArticle.Title, sourceArticle.Slug)
	targetArticle = save(dest, targetArticle.ContentID, targetArticle.Title, targetArticle.Slug)
	firstLive := publish(source, sourceArticle, sourcePath)
	publish(dest, targetArticle, targetPath)
	keyPath := filepath.Join(root, "source.key")
	run(source, "keygen", "--key-file", keyPath)
	var key storage.SyndicationKey
	must(json.Unmarshal(run(source, "register", "--key-file", keyPath), &key))
	export := func(name string) storage.SyndicationUpdate {
		t.Helper()
		file := filepath.Join(root, name+".json")
		run(source, "export", "--content-id", sourceArticle.ContentID.String(), "--key-file", keyPath, "--output", file)
		raw, err := os.ReadFile(file)
		must(err)
		var update storage.SyndicationUpdate
		must(json.Unmarshal(raw, &update))
		return update
	}
	first := export("first")
	if first.Generation != firstLive.Generation || first.Package == nil || first.Package.Entries[0].Revision != firstLive.Revision {
		t.Fatal("source did not export the exact public generation")
	}

	const desk = "https://syndication-desk.example"
	handler, err := siteHandler(ctx, dest.site, dest.host, dest.store, siteConfig{
		public: "https://syndication-public.example", admin: desk, preview: "https://syndication-preview.example", themesDir: t.TempDir()})
	must(err)
	editor, err := access.New(dest.store).CreateUser(ctx, dest.site, "syndication-editor", uuid.NewString(), access.Editor, "uk", false)
	must(err)
	session, err := access.New(dest.store).SignIn(ctx, dest.site, "syndication-admin", dest.password)
	must(err)
	endpoint := "/api/v1/content/" + targetArticle.ContentID.String() + "/syndication"
	call := func(method, path string, input any, expected int) storage.SyndicationResult {
		t.Helper()
		raw, err := json.Marshal(input)
		must(err)
		req := httptest.NewRequest(method, desk+path, bytes.NewReader(raw))
		req.AddCookie(&http.Cookie{Name: "__Host-pressprout", Value: session.Token})
		req.Header.Set("Origin", desk)
		req.Header.Set("Content-Type", "application/json")
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, req)
		if response.Code != expected {
			t.Fatalf("%s %s got %d, want %d (%s)", method, path, response.Code, expected, response.Body.String())
		}
		var result storage.SyndicationResult
		if expected == http.StatusOK {
			must(json.Unmarshal(response.Body.Bytes(), &result))
		}
		return result
	}
	post := func(in storage.SyndicationInput, expected int) storage.SyndicationResult {
		t.Helper()
		return call(http.MethodPost, endpoint, in, expected)
	}
	consent := storage.SyndicationInput{Operation: "preview-consent", Update: &first, TrustedKeyID: key.KeyID}
	wrong := consent
	wrong.TrustedKeyID = first.Signature[:64]
	post(wrong, 422)
	unmapped := post(consent, 200).Plan
	if len(unmapped.Entries[0].Dependencies) != 2 || len(unmapped.Entries[0].Conflicts) != 2 {
		t.Fatalf("missing dependency mappings were not reported: %+v", unmapped)
	}
	blockedConsent := consent
	blockedConsent.Operation, blockedConsent.ExpectedPlan = "consent", unmapped.Fingerprint
	beforeBlocked, err := dest.store.ContentStatus(ctx, dest.site, targetArticle.ContentID)
	must(err)
	post(blockedConsent, 409)
	unchanged, err := dest.store.ContentStatus(ctx, dest.site, targetArticle.ContentID)
	must(err)
	if unchanged.Version != beforeBlocked.Version || unchanged.DraftRevision != beforeBlocked.DraftRevision {
		t.Fatalf("blocked consent modified the current draft: %+v", unchanged)
	}
	invalidMedia := consent
	invalidMedia.Mappings = storage.ContentPromotionMappings{Articles: mappings.Articles, Media: map[uuid.UUID]uuid.UUID{sourceImage: notImage}}
	if invalid := post(invalidMedia, 200).Plan; !slices.Contains(invalid.Entries[0].Conflicts, "mapped_media_unavailable") {
		t.Fatalf("invalid media target was accepted: %+v", invalid)
	}
	consent.Mappings = mappings
	editorInput := consent
	editorInput.SiteID, editorInput.ActorID, editorInput.ContentID = dest.site, editor, targetArticle.ContentID
	editorPlan, err := dest.store.Syndication(ctx, editorInput)
	must(err)
	if !slices.Contains(editorPlan.Plan.Entries[0].Conflicts, "mapped_media_unavailable") {
		t.Fatalf("editor accepted an unshared destination version: %+v", editorPlan)
	}
	plan := post(consent, 200).Plan
	if plan == nil || plan.Entries[0].Action != "unchanged" || len(plan.Entries[0].Conflicts) != 0 {
		t.Fatalf("unexpected consent plan: %+v", plan)
	}
	consent.Operation, consent.ExpectedPlan = "consent", plan.Fingerprint
	connected := post(consent, 200).Subscription
	if connected.KeyID != key.KeyID || connected.SourceContentID != sourceArticle.ContentID || connected.SourceLocale != "en" {
		t.Fatalf("unexpected pinned source: %+v", connected)
	}
	if retry := post(consent, 200); retry.Draft == nil || retry.Draft.Revision != targetArticle.Revision {
		t.Fatal("initial consent retry did not recover the draft receipt")
	}

	publish(source, save(source, sourceArticle.ContentID, "Source title 2", "shared-2"), sourcePath)
	second := export("second")
	sourceSelectedImage = registerImage(source, "image/jpeg")
	destNextImage := registerImage(dest, "image/png")
	thirdDraft := save(source, sourceArticle.ContentID, "Source title 3", "shared-3")
	unpublished := export("still-second")
	if unpublished.Signature != second.Signature {
		t.Fatal("an unreleased source draft changed the signed update")
	}
	publish(source, thirdDraft, sourcePath)
	third := export("third")
	mappings.Media = map[uuid.UUID]uuid.UUID{sourceSelectedImage: destNextImage}
	must(dest.store.SetMediaEditorial(ctx, dest.site, destNextImage, true))
	foreignPublic, foreignSecret, err := ed25519.GenerateKey(nil)
	must(err)
	foreign := third
	foreign.PublicKey = hex.EncodeToString(foreignPublic)
	foreignDigest := sha256.Sum256(foreignPublic)
	foreign.KeyID, foreign.Signature = hex.EncodeToString(foreignDigest[:]), ""
	unsigned, err := json.Marshal(foreign)
	must(err)
	message := jsontext.Value(unsigned)
	must(message.Canonicalize(jsontext.CanonicalizeRawInts(false), jsontext.CanonicalizeRawFloats(false)))
	foreign.Signature = hex.EncodeToString(ed25519.Sign(foreignSecret, message))
	post(storage.SyndicationInput{Operation: "receive", Update: &foreign}, 422)

	legacy := storage.ContentPromotionInput{SiteID: dest.site, ActorID: dest.actor, Package: *third.Package,
		Targets: []storage.ContentPromotionTarget{{SourceContentID: sourceArticle.ContentID, TypeID: dest.kind, Locale: "uk"}}}
	legacyPlan, err := dest.store.PlanContentPromotion(ctx, legacy)
	must(err)
	if !slices.Contains(legacyPlan.Entries[0].Conflicts, "signed_syndication_subscription") {
		t.Fatal("unsigned content promotion can bypass the signed source subscription")
	}
	tampered := third
	tampered.Package = new(storage.ContentPackage)
	*tampered.Package = *third.Package
	tampered.Package.Entries = slices.Clone(third.Package.Entries)
	tampered.Package.Entries[0].Document.Title = "Tampered"
	post(storage.SyndicationInput{Operation: "receive", Update: &tampered}, 422)
	post(storage.SyndicationInput{Operation: "receive", Update: &third}, 200)
	current := post(storage.SyndicationInput{Operation: "receive", Update: &third}, 200).Subscription
	if current.LatestGeneration != third.Generation || current.Version != connected.Version+1 || current.AcceptedGeneration != first.Generation {
		t.Fatal("exact replay changed the subscription")
	}
	post(storage.SyndicationInput{Operation: "receive", Update: &second}, 412)
	save(dest, targetArticle.ContentID, "Local title", "original")
	conflict := post(storage.SyndicationInput{Operation: "preview", Mappings: mappings}, 200).Plan
	if !slices.ContainsFunc(conflict.Entries[0].Changes, func(change storage.ContentPromotionChange) bool {
		return change.Path == "title" && change.SourceChanged && change.LocalChanged &&
			change.LocalExcerpt == "Local title" && change.IncomingExcerpt == "Source title 3"
	}) || len(conflict.Entries[0].Conflicts) == 0 {
		t.Fatalf("missing competing title edits: %+v", conflict)
	}
	editorInput = storage.SyndicationInput{SiteID: dest.site, ActorID: editor, ContentID: targetArticle.ContentID, Operation: "preview", Mappings: mappings}
	beforePreview, err := dest.store.ContentStatus(ctx, dest.site, targetArticle.ContentID)
	must(err)
	for _, choice := range []string{"source", "local"} {
		editorInput.Choices = map[string]string{"title": choice}
		preview, err := dest.store.Syndication(ctx, editorInput)
		must(err)
		if !slices.ContainsFunc(preview.Plan.Entries[0].Changes, func(change storage.ContentPromotionChange) bool {
			return change.Path == "title" && change.Resolution == choice && change.LocalExcerpt == "Local title" && change.IncomingExcerpt == "Source title 3"
		}) {
			t.Fatalf("second editor could not compare title edits: %+v", preview.Plan)
		}
	}
	afterPreview, err := dest.store.ContentStatus(ctx, dest.site, targetArticle.ContentID)
	must(err)
	if beforePreview.Version != afterPreview.Version || beforePreview.DraftRevision != afterPreview.DraftRevision {
		t.Fatal("preview wrote a draft")
	}
	choices := map[string]string{"title": "local"}
	plan = post(storage.SyndicationInput{Operation: "preview", Choices: choices, Mappings: mappings}, 200).Plan
	save(dest, targetArticle.ContentID, "Revised local title", "original")
	accept := storage.SyndicationInput{Operation: "accept", Choices: choices, Mappings: mappings, ExpectedVersion: current.Version, ExpectedPlan: plan.Fingerprint}
	post(accept, 412)
	plan = post(storage.SyndicationInput{Operation: "preview", Choices: choices, Mappings: mappings}, 200).Plan
	accept.ExpectedPlan = plan.Fingerprint
	changed := accept
	changed.Mappings.Media = map[uuid.UUID]uuid.UUID{sourceSelectedImage: destImage}
	post(changed, 412)
	expectedTitle := "Revised local title"
	var accepted storage.SyndicationResult
	if browser := os.Getenv("PRESSPROUT_TEST_SYNDICATION_BROWSER"); browser != "" {
		serve := func(db installation) string {
			server := httptest.NewUnstartedServer(nil)
			t.Cleanup(server.Close)
			admin := "http://" + server.Listener.Addr().String()
			handler, err := siteHandler(ctx, db.site, db.host, db.store, siteConfig{
				admin: admin, public: "https://public.example", preview: "https://preview.example", themesDir: t.TempDir()})
			must(err)
			server.Config.Handler = handler
			server.Start()
			return admin
		}
		expectedTitle = "Browser local title"
		input, err := json.Marshal(map[string]any{
			"source": serve(source), "destination": serve(dest), "sourcePassword": source.password, "destinationPassword": dest.password,
			"sourceTitle": thirdDraft.Title, "localTitle": expectedTitle, "previousTitle": "Revised local title", "previousSlug": "original",
			"articleID": destRelated.ContentID, "mediaID": destNextImage, "newSlug": "shared-3",
		})
		must(err)
		command := exec.CommandContext(ctx, "node", browser)
		command.Stdin = bytes.NewReader(input)
		output, err := command.Output()
		if err != nil {
			if exit, ok := err.(*exec.ExitError); ok {
				stderr := strings.ReplaceAll(string(exit.Stderr), source.password, "[redacted]")
				t.Log(strings.ReplaceAll(stderr, dest.password, "[redacted]"))
			}
			t.Fatalf("two-installation Chromium acceptance failed: %v", err)
		}
		must(json.Unmarshal(output, &accept))
	} else {
		accepted = post(accept, 200)
	}
	repeated := post(accept, 200)
	if accepted.Draft == nil && os.Getenv("PRESSPROUT_TEST_SYNDICATION_BROWSER") != "" {
		accepted = repeated
	}
	if accepted.Draft == nil || repeated.Draft == nil || *accepted.Draft != *repeated.Draft {
		t.Fatal("accept retry did not return the same draft receipt")
	}
	draft, err := dest.store.GetRevision(ctx, targetArticle.ContentID, dest.kind, accepted.Draft.Revision)
	must(err)
	if draft.Title != expectedTitle || draft.Slug != "shared-3" {
		t.Fatal("the accepted draft did not retain the local title and take the source slug")
	}
	hasReference := func(field, destination uuid.UUID) bool {
		return slices.ContainsFunc(draft.Values, func(value storage.FieldValue) bool {
			return value.FieldID == field && value.Reference != nil && *value.Reference == destination
		})
	}
	if !hasReference(field, destRelated.ContentID) || !hasReference(imageField, destNextImage) ||
		!bytes.Contains(draft.Body, []byte(destNextImage.String())) || bytes.Contains(draft.Body, []byte(sourceSelectedImage.String())) {
		t.Fatal("the transfer did not retain destination article and inline media identity")
	}
	publish(source, save(source, sourceArticle.ContentID, "Source title 4", "shared-4"), sourcePath)
	fourth := export("fourth")
	pending := post(storage.SyndicationInput{Operation: "receive", Update: &fourth}, 200).Subscription
	declined := post(storage.SyndicationInput{Operation: "decline", ExpectedVersion: pending.Version}, 200)
	if declined.Draft != nil || declined.Subscription.ProposalState != "declined" ||
		declined.Subscription.AcceptedGeneration != third.Generation {
		t.Fatal("decline advanced the accepted baseline")
	}
	status, err := source.store.ContentStatus(ctx, source.site, sourceArticle.ContentID)
	must(err)
	must(source.store.Unpublish(ctx, storage.PublicationChange{SiteID: source.site, ContentID: sourceArticle.ContentID, ActorID: source.actor, ExpectedVersion: status.Version}))
	revoked := export("revocation")
	if revoked.Kind != "revocation" || revoked.Package != nil || revoked.Generation <= third.Generation {
		t.Fatal("invalid signed revocation")
	}
	receiveFile := filepath.Join(root, "receive-revocation.json")
	raw, err := json.Marshal(storage.SyndicationInput{Operation: "receive", Update: &revoked})
	must(err)
	must(os.WriteFile(receiveFile, raw, 0o600))
	var received storage.SyndicationResult
	must(json.Unmarshal(run(dest, "review", "--content-id", targetArticle.ContentID.String(), "--file", receiveFile), &received))
	post(storage.SyndicationInput{Operation: "accept", ExpectedVersion: received.Subscription.Version, ExpectedPlan: plan.Fingerprint}, 412)
	if call(http.MethodGet, endpoint, nil, 200).Subscription.ProposalState != "pending" {
		t.Fatal("stale draft decision accepted a revocation")
	}
	revocation := post(storage.SyndicationInput{Operation: "accept", ExpectedVersion: received.Subscription.Version}, 200)
	if revocation.Subscription.State != "revoked" || revocation.Draft != nil {
		t.Fatal("revocation mutated the local draft")
	}
	detached := post(storage.SyndicationInput{Operation: "detach", ExpectedVersion: revocation.Subscription.Version}, 200)
	if detached.Subscription.State != "detached" {
		t.Fatal("detach did not close the subscription")
	}
	post(storage.SyndicationInput{Operation: "receive", Update: &revoked}, 409)
	renew := storage.SyndicationInput{Operation: "preview-consent", Update: &fourth, TrustedKeyID: key.KeyID, ExpectedVersion: detached.Subscription.Version, Mappings: mappings}
	post(renew, 412)
	publish(source, save(source, sourceArticle.ContentID, "Source title 5", "shared-5"), sourcePath)
	fifth := export("fifth")
	renew.Update = &fifth
	renewalPlan := post(renew, 200).Plan
	renew.Operation = "consent"
	renew.ExpectedPlan = plan.Fingerprint
	post(renew, 412)
	renew.ExpectedPlan = renewalPlan.Fingerprint
	renewed := post(renew, 200)
	if renewed.Subscription.Version != detached.Subscription.Version+1 || renewed.Subscription.State != "active" || renewed.Draft == nil {
		t.Fatal("renewal did not reactivate subscription")
	}
	renewedDraft, err := dest.store.GetRevision(ctx, targetArticle.ContentID, dest.kind, renewed.Draft.Revision)
	must(err)
	if renewedDraft.Title != expectedTitle || renewedDraft.Slug != "shared-5" {
		t.Fatal("renewal lost local override or missed incoming edit")
	}
	post(storage.SyndicationInput{Operation: "receive", Update: &revoked}, 412)
	live, _, err := dest.store.ResolvePublic(ctx, dest.site, dest.host, targetPath)
	must(err)
	if live.Revision != targetArticle.Revision {
		t.Fatal("syndication altered the destination publication")
	}
}
