package storage

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
)

var promotionTranslationSite = uuid.MustParse("40000000-0000-4000-8000-000000000701")
var promotionTranslationType = uuid.MustParse("40000000-0000-4000-8000-000000000702")
var promotionTranslationAnchor = uuid.MustParse("40000000-0000-4000-8000-000000000703")
var promotionTranslationSourceSite = uuid.MustParse("40000000-0000-4000-8000-000000000704")
var promotionTranslationSourceType = uuid.MustParse("40000000-0000-4000-8000-000000000705")
var promotionTranslationSourceArticle = uuid.MustParse("40000000-0000-4000-8000-000000000706")
var promotionTranslationFields = []FieldDefinition{
	{ID: uuid.MustParse("40000000-0000-4000-8000-000000000711"), Key: "topic_id", Kind: "text", Required: true, TranslationPolicy: TranslationShared},
	{ID: uuid.MustParse("40000000-0000-4000-8000-000000000712"), Key: "copy_note", Kind: "text", TranslationPolicy: TranslationCopyOnce},
	{ID: uuid.MustParse("40000000-0000-4000-8000-000000000713"), Key: "source_only", Kind: "text", TranslationPolicy: TranslationExcluded},
	{ID: uuid.MustParse("40000000-0000-4000-8000-000000000714"), Key: "summary", Kind: "text"},
}

func TestContentPromotionTranslationWireCompatibility(t *testing.T) {
	source := uuid.MustParse("40000000-0000-4000-8000-000000000721")
	target := ContentPromotionTarget{SourceContentID: source, TypeID: promotionTranslationType, Locale: "uk"}
	raw, err := json.Marshal(target)
	if err != nil {
		t.Fatal(err)
	}
	expected := "{\"source_content_id\":\"" + source.String() + "\",\"content_id\":\"00000000-0000-0000-0000-000000000000\",\"type_id\":\"" + promotionTranslationType.String() + "\",\"locale\":\"uk\"}"
	if string(raw) != expected {
		t.Fatalf("legacy target serialization changed: %s", raw)
	}
	plan := ContentPromotionPlan{Fingerprint: "reviewed", Entries: []ContentPromotionItem{{SourceContentID: source, ContentID: promotionTranslationAnchor, Action: "create"}}}
	raw, err = json.Marshal(plan)
	if err != nil {
		t.Fatal(err)
	}
	expected = "{\"fingerprint\":\"reviewed\",\"entries\":[{\"source_content_id\":\"" + source.String() + "\",\"content_id\":\"" + promotionTranslationAnchor.String() + "\",\"action\":\"create\"}]}"
	if string(raw) != expected {
		t.Fatal("legacy plan serialization changed")
	}

	// Pin the complete old preview-digest input, not just the new optional DTO.
	legacyTarget := `{"source_content_id":"%s","content_id":"00000000-0000-0000-0000-000000000000","type_id":"%s","locale":"uk"}`
	legacyPackage := `{"format":"pressprout.content","version":1,"source_site_id":"%s","entries":[{"content_id":"%s","revision":1,"namespace":"contract","type_key":"article","locale":"uk","schema_digest":"%s","document":{"title":"Legacy","slug":"","body":[]}}]}`
	legacyEntries := `[{"source_content_id":"%s","content_id":"%s","action":"create"}]`
	legacyInput := `{"Input":{"SiteID":"%s","ActorID":"%s","HostID":"00000000-0000-0000-0000-000000000000","Package":%s,"Targets":[%s]},"Entries":%s}`
	legacyWire := fmt.Sprintf(legacyInput, promotionTranslationSite, source, fmt.Sprintf(legacyPackage, promotionTranslationSourceSite, source, strings.Repeat("0", 64)), fmt.Sprintf(legacyTarget, source, promotionTranslationType), fmt.Sprintf(legacyEntries, source, promotionTranslationAnchor))
	input := ContentPromotionInput{SiteID: promotionTranslationSite, ActorID: source, Package: ContentPackage{Format: contentPackageFormat, Version: 1, SourceSiteID: promotionTranslationSourceSite, Entries: []ContentPackageEntry{{ContentPackageSelection: ContentPackageSelection{ContentID: source, Revision: 1}, Namespace: "contract", TypeKey: "article", Locale: "uk", SchemaDigest: strings.Repeat("0", 64), Document: ContentPromotionDocument{Title: "Legacy", Body: json.RawMessage("[]")}}}}, Targets: []ContentPromotionTarget{target}}
	got, err := promotionDigest(struct {
		Input   ContentPromotionInput
		Entries []ContentPromotionItem
	}{input, plan.Entries})
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256([]byte(legacyWire))
	if got != hex.EncodeToString(sum[:]) {
		t.Fatal("no-option preview fingerprint changed")
	}

	for _, input := range []ContentPromotionTranslationSource{{}, {ContentID: source, Revision: 1}, {ContentID: source, Version: 1}} {
		target.TranslationSource = &input
		if err := validateContentPromotion(ContentPromotionInput{SiteID: promotionTranslationSite, ActorID: source, Targets: []ContentPromotionTarget{target}, Package: ContentPackage{Format: contentPackageFormat, Version: 2, SourceSiteID: promotionTranslationSourceSite, Entries: []ContentPackageEntry{{ContentPackageSelection: ContentPackageSelection{ContentID: source, Revision: 1}, Namespace: "contract", TypeKey: "article", Locale: "uk", SchemaDigest: strings.Repeat("0", 64), Document: ContentPromotionDocument{Title: "Native", Body: json.RawMessage("[]"), Assignments: &ContentPromotionAssignments{}}}}}}); err == nil {
			t.Fatal("incomplete destination anchor accepted")
		}
	}
}

func TestContentPromotionTranslationContract(t *testing.T) {
	ctx, store, engine, dsn := contractStore(t, false)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	fields := slices.Clone(promotionTranslationFields)
	actor, err := store.CreateSiteUser(ctx, promotionTranslationSite, "translation-promotion-owner", "fixture-verifier", UserGrant{Role: "admin"}, true)
	must(err)
	sourceActor, err := store.CreateSiteUser(ctx, promotionTranslationSourceSite, "translation-promotion-source", "fixture-verifier", UserGrant{Role: "admin"}, true)
	must(err)
	for _, definition := range []TypeDefinition{{SiteID: promotionTranslationSite, TypeID: promotionTranslationType, Namespace: "contract", Key: "article", Label: "Native translations", Fields: fields}, {SiteID: promotionTranslationSourceSite, TypeID: promotionTranslationSourceType, Namespace: "contract", Key: "article", Label: "Source", Fields: fields}} {
		must(store.ProvisionType(ctx, definition))
	}
	values := func(summary, copy string) []FieldValue {
		texts := []string{"stable.topic", copy, "source-only native text", summary}
		result := make([]FieldValue, 0, len(texts))
		for i, text := range texts {
			result = append(result, FieldValue{ID: uuid.New(), FieldID: fields[i].ID, Kind: "text", State: "scalar", Ordinal: int64(i), Text: new(text)})
		}
		return result
	}
	anchor, err := store.CreateDraft(ctx, CreateDraftInput{SiteID: promotionTranslationSite, TypeID: promotionTranslationType, ContentID: promotionTranslationAnchor, OwnerID: actor, EditorID: actor, Locale: "en", Title: "Native anchor title stays private to its read", Body: json.RawMessage("[]"), Values: values("Anchor summary", "Original copy-once text")})
	must(err)
	source, err := store.CreateDraft(ctx, CreateDraftInput{SiteID: promotionTranslationSourceSite, TypeID: promotionTranslationSourceType, ContentID: promotionTranslationSourceArticle, OwnerID: sourceActor, EditorID: sourceActor, Locale: "uk", Title: "Незалежний український текст", Body: json.RawMessage("[]"), Values: values("Самостійний короткий опис", "Source package copy is not authoritative")})
	must(err)
	export := func(snap Snapshot) ContentPackage {
		artifact, err := store.ExportContentPackage(ctx, promotionTranslationSourceSite, sourceActor, []ContentPackageSelection{{ContentID: snap.ContentID, Revision: snap.Revision}})
		must(err)
		// As in native translation input, the transfer supplies translated fields;
		// shared/copy-once fields come from the reviewed destination anchor.
		artifact.Entries[0].Document.Values = filterTranslationValues(artifact.Entries[0].Document.Values, translationPolicies(fields), TranslationTranslated, true)
		return artifact
	}
	in := ContentPromotionInput{SiteID: promotionTranslationSite, ActorID: actor, Package: export(source), Targets: []ContentPromotionTarget{{SourceContentID: source.ContentID, TypeID: promotionTranslationType, Locale: "uk", TranslationSource: &ContentPromotionTranslationSource{ContentID: anchor.ContentID, Revision: anchor.Revision, Version: anchor.Version}}}}
	preview := func(input ContentPromotionInput) ContentPromotionPlan {
		t.Helper()
		p, err := store.PlanContentPromotion(ctx, input)
		must(err)
		return p
	}
	plan := preview(in)
	if len(plan.Entries) != 1 || len(plan.Entries[0].Conflicts) != 0 || plan.Entries[0].TranslationSource == nil || plan.Entries[0].TranslationSource.TranslationGroupID != anchor.TranslationGroupID {
		t.Fatalf("native translation plan failed: %+v", plan)
	}
	second := preview(in)
	if second.Fingerprint != plan.Fingerprint {
		t.Fatal("copy-once random occurrence IDs destabilized preview")
	}
	raw, err := json.Marshal(plan)
	must(err)
	for _, private := range []string{"stable.topic", "Original copy-once text", "Native anchor title stays private", "Anchor summary"} {
		if strings.Contains(string(raw), private) {
			t.Fatal("plan included anchor content")
		}
	}
	request := uuid.New()
	receipt, err := store.ApplyContentPromotion(ctx, in, request, plan.Fingerprint)
	must(err)
	created := receipt.Entries[0]
	read, err := store.GetRevision(ctx, created.ContentID, promotionTranslationType, created.Revision)
	must(err)
	if read.TranslationGroupID != anchor.TranslationGroupID || read.SharedEditionID != anchor.SharedEditionID || read.Title != source.Title {
		t.Fatal("creation lost native language group, shared edition or independent title")
	}
	byField := func(values []FieldValue, id uuid.UUID) *FieldValue {
		for i := range values {
			if values[i].FieldID == id {
				return &values[i]
			}
		}
		return nil
	}
	shared, copied, translated := byField(read.Values, fields[0].ID), byField(read.Values, fields[1].ID), byField(read.Values, fields[3].ID)
	if shared == nil || copied == nil || translated == nil || *shared.Text != "stable.topic" || *copied.Text != "Original copy-once text" || *translated.Text != "Самостійний короткий опис" || byField(read.Values, fields[2].ID) != nil {
		t.Fatal("native shared/copy-once/excluded/translated policy was not applied")
	}
	if copied.ID == byField(anchor.Values, fields[1].ID).ID {
		t.Fatal("copy-once occurrence identity was reused")
	}
	replay, err := store.ApplyContentPromotion(ctx, in, request, plan.Fingerprint)
	must(err)
	if string(rawPromotionValue(replay)) != string(rawPromotionValue(receipt)) {
		t.Fatal("request receipt changed")
	}
	// An unrelated destination cannot be reparented by a transfer.
	unrelated, err := store.CreateDraft(ctx, CreateDraftInput{SiteID: promotionTranslationSite, TypeID: promotionTranslationType, OwnerID: actor, EditorID: actor, Locale: "uk", Title: "Unrelated", Body: json.RawMessage("[]"), Values: values("Other", "Other copy")})
	must(err)
	wrong := in
	wrong.Targets = slices.Clone(in.Targets)
	wrong.Targets[0].ContentID = unrelated.ContentID
	if !slices.Contains(preview(wrong).Entries[0].Conflicts, "different_linked_destination") {
		t.Fatal("existing source binding was silently moved")
	}
	// A live source version change invalidates the reviewed anchor without
	// extending or silently replacing it with another group member.
	anchorValues := slices.Clone(anchor.Values)
	for i := range anchorValues {
		if anchorValues[i].FieldID == fields[1].ID {
			anchorValues[i].Text = new("New anchor copy-once text")
		}
	}
	anchor, err = store.SaveDraft(ctx, SaveDraftInput{ContentID: anchor.ContentID, TypeID: anchor.TypeID, EditorID: actor, ExpectedVersion: anchor.Version, Title: "Updated anchor", Body: anchor.Body, Values: anchorValues})
	must(err)
	if _, err := store.ApplyContentPromotion(ctx, in, uuid.New(), plan.Fingerprint); !errors.Is(err, ErrPromotionPrecondition) {
		t.Fatal("stale anchor preview was applied", err)
	}
	in.Targets[0].TranslationSource = &ContentPromotionTranslationSource{ContentID: anchor.ContentID, Revision: anchor.Revision, Version: anchor.Version}
	// A destination-owned copy-once correction must survive subsequent source
	// corrections, as must the existing native shared edition.
	localValues := slices.Clone(read.Values)
	for i := range localValues {
		if localValues[i].FieldID == fields[1].ID {
			localValues[i].Text = new("Destination copy-once correction")
		}
	}
	local, err := store.SaveDraft(ctx, SaveDraftInput{ContentID: read.ContentID, TypeID: read.TypeID, EditorID: actor, ExpectedVersion: created.Version, Title: read.Title, Body: read.Body, Values: localValues})
	must(err)
	sourceValues := slices.Clone(source.Values)
	for i := range sourceValues {
		if sourceValues[i].FieldID == fields[3].ID {
			sourceValues[i].Text = new("Виправлений український опис")
		}
	}
	source, err = store.SaveDraft(ctx, SaveDraftInput{ContentID: source.ContentID, TypeID: source.TypeID, EditorID: sourceActor, ExpectedVersion: source.Version, Title: "Виправлена назва", Body: source.Body, Values: sourceValues})
	must(err)
	in.Package = export(source)
	update := preview(in)
	if len(update.Entries[0].Conflicts) != 0 {
		t.Fatalf("translation correction conflicts: %+v", update.Entries[0].Conflicts)
	}
	corrected, err := store.ApplyContentPromotion(ctx, in, uuid.New(), update.Fingerprint)
	must(err)
	correctedRead, err := store.GetRevision(ctx, local.ContentID, promotionTranslationType, corrected.Entries[0].Revision)
	must(err)
	if *byField(correctedRead.Values, fields[1].ID).Text != "Destination copy-once correction" || *byField(correctedRead.Values, fields[3].ID).Text != "Виправлений український опис" || correctedRead.SharedEditionID != read.SharedEditionID {
		t.Fatal("source correction overwrote destination-managed fields")
	}
	// Current role and object/locale scope, not group membership, authorize reads
	// and creation. Publishers cannot create; locale editors cannot read another locale.
	for _, grant := range []UserGrant{{Role: "publisher"}, {Role: "editor", Locale: "uk"}, {Role: "editor", ObjectID: anchor.ContentID}} {
		id, err := store.CreateSiteUser(ctx, promotionTranslationSite, uuid.NewString(), "fixture-verifier", grant, false)
		must(err)
		denied := in
		denied.ActorID = id
		if _, err := store.PlanContentPromotion(ctx, denied); !errors.Is(err, ErrPromotionForbidden) {
			t.Fatal("restricted role or scope admitted", err)
		}
	}
	// Different sites never resolve an otherwise real source article.
	wrong = in
	wrong.Targets = slices.Clone(in.Targets)
	wrong.Targets[0].TranslationSource = &ContentPromotionTranslationSource{ContentID: source.ContentID, Revision: source.Revision, Version: source.Version}
	if !slices.Contains(preview(wrong).Entries[0].Conflicts, "translation_source_unavailable_or_changed") {
		t.Fatal("cross-site anchor accepted")
	}
	// Concurrent independent source entries compete for a single native locale.
	arabic, err := store.CreateDraft(ctx, CreateDraftInput{SiteID: promotionTranslationSourceSite, TypeID: promotionTranslationSourceType, OwnerID: sourceActor, EditorID: sourceActor, Locale: "ar", Title: "نص مستقل", Body: json.RawMessage("[]"), Values: values("وصف مستقل", "Source copy")})
	must(err)
	ar := in
	ar.Package = export(arabic)
	ar.Targets = []ContentPromotionTarget{{SourceContentID: arabic.ContentID, TypeID: promotionTranslationType, Locale: "ar", TranslationSource: in.Targets[0].TranslationSource}}
	arPlan := preview(ar)
	if len(arPlan.Entries[0].Conflicts) != 0 {
		t.Fatal("Arabic native creation unavailable")
	}
	otherArabic, err := store.CreateDraft(ctx, CreateDraftInput{SiteID: promotionTranslationSourceSite, TypeID: promotionTranslationSourceType, OwnerID: sourceActor, EditorID: sourceActor, Locale: "ar", Title: "Another independently authored Arabic edition", Body: json.RawMessage("[]"), Values: values("Another Arabic summary", "Source copy")})
	must(err)
	otherAR := ar
	otherAR.Package = export(otherArabic)
	otherAR.Targets = []ContentPromotionTarget{{SourceContentID: otherArabic.ContentID, TypeID: promotionTranslationType, Locale: "ar", TranslationSource: in.Targets[0].TranslationSource}}
	otherPlan := preview(otherAR)
	duplicate := ar
	duplicate.Package.Entries = append(slices.Clone(ar.Package.Entries), otherAR.Package.Entries...)
	duplicate.Targets = append(slices.Clone(ar.Targets), otherAR.Targets...)
	dupPlan := preview(duplicate)
	if !slices.ContainsFunc(dupPlan.Entries, func(item ContentPromotionItem) bool {
		return slices.Contains(item.Conflicts, "duplicate_translation_locale")
	}) {
		t.Fatal("same-batch duplicate locale was accepted")
	}
	_, err = store.ApplyContentPromotion(ctx, duplicate, uuid.New(), dupPlan.Fingerprint)
	if !errors.Is(err, ErrPromotionConflict) {
		t.Fatal("duplicate-locale batch was partly applied", err)
	}
	type outcome struct {
		input   ContentPromotionInput
		receipt ContentPromotionReceipt
		err     error
	}
	var wg sync.WaitGroup
	results := make(chan outcome, 2)
	start := make(chan struct{})
	for _, proposal := range []struct {
		input ContentPromotionInput
		plan  ContentPromotionPlan
	}{{ar, arPlan}, {otherAR, otherPlan}} {
		wg.Go(func() {
			<-start
			receipt, err := store.ApplyContentPromotion(ctx, proposal.input, uuid.New(), proposal.plan.Fingerprint)
			results <- outcome{proposal.input, receipt, err}
		})
	}
	close(start)
	wg.Wait()
	close(results)
	winners := 0
	var arWinnerID uuid.UUID
	for result := range results {
		if result.err == nil {
			winners++
			ar = result.input
			arWinnerID = result.receipt.Entries[0].ContentID
		} else if !errors.Is(result.err, ErrPromotionPrecondition) && !errors.Is(result.err, ErrPromotionConflict) && !errors.Is(result.err, ErrConflict) {
			t.Fatal(result.err)
		}
	}
	if winners != 1 {
		t.Fatal("native locale uniqueness did not serialize concurrent transfers")
	}

	// Historical source revision is explicit; its CAS still pins the current item.
	historicalSource, err := store.CreateDraft(ctx, CreateDraftInput{SiteID: promotionTranslationSourceSite, TypeID: promotionTranslationSourceType, OwnerID: sourceActor, EditorID: sourceActor, Locale: "es", Title: "Edición independiente", Body: json.RawMessage("[]"), Values: values("Resumen", "Source copy")})
	must(err)
	historical := in
	historical.Package = export(historicalSource)
	historical.Targets = []ContentPromotionTarget{{SourceContentID: historicalSource.ContentID, TypeID: promotionTranslationType, Locale: "es", TranslationSource: &ContentPromotionTranslationSource{ContentID: anchor.ContentID, Revision: 1, Version: anchor.Version}}}
	hp := preview(historical)
	if len(hp.Entries[0].Conflicts) != 0 {
		t.Fatal("exact historical source refused")
	}
	hr, err := store.ApplyContentPromotion(ctx, historical, uuid.New(), hp.Fingerprint)
	must(err)
	hs, err := store.GetRevision(ctx, hr.Entries[0].ContentID, promotionTranslationType, 1)
	must(err)
	if value := byField(hs.Values, fields[1].ID); value == nil || *value.Text != "Original copy-once text" {
		t.Fatal("historical source silently replaced by current fields")
	}
	policy, err := store.ArticleQualityPolicy(ctx, promotionTranslationSite, hs.ContentID, actor)
	must(err)
	if policy.SourceContentID == nil || *policy.SourceContentID != anchor.ContentID || policy.SourceRevision != 1 || !policy.TranslationStale {
		t.Fatal("native source provenance missing or source acknowledged implicitly")
	}
	// Adoption compares translated content and establishes only missing source
	// provenance, without rewriting shared/copy-once values or a review deadline.
	adopt := func(locale string, withDeadline bool) (ContentPromotionInput, Snapshot) {
		t.Helper()
		origin, err := store.CreateDraft(ctx, CreateDraftInput{SiteID: promotionTranslationSourceSite, TypeID: promotionTranslationSourceType, OwnerID: sourceActor, EditorID: sourceActor, Locale: locale, Title: "Existing native " + locale, Body: json.RawMessage("[]"), Values: values("Independent "+locale, "Source copy")})
		must(err)
		// An adoptable existing edition retains the source translated occurrence
		// identities; equal prose alone does not authorize matching unrelated rows.
		localValues := filterTranslationValues(values("Independent "+locale, "Destination existing copy"), translationPolicies(fields), TranslationTranslated, false)
		localValues = filterTranslationValues(localValues, translationPolicies(fields), TranslationExcluded, false)
		localValues = rebaseOrdinals(append(localValues, filterTranslationValues(origin.Values, translationPolicies(fields), TranslationTranslated, true)...))
		existing, err := store.CreateDraft(ctx, CreateDraftInput{SiteID: promotionTranslationSite, TypeID: promotionTranslationType, TranslationGroupID: anchor.TranslationGroupID, OwnerID: actor, EditorID: actor, Locale: locale, Title: origin.Title, Body: origin.Body, Values: localValues})
		must(err)
		if withDeadline {
			deadline := time.Date(2036, 1, 1, 0, 0, 0, 0, time.UTC)
			_, err = store.SetArticleQualityPolicy(ctx, QualityPolicyChange{SiteID: promotionTranslationSite, ContentID: existing.ContentID, ActorID: actor, ReviewDueAt: &deadline})
			must(err)
		}
		input := in
		input.Package = export(origin)
		input.Targets = []ContentPromotionTarget{{SourceContentID: origin.ContentID, ContentID: existing.ContentID, TypeID: promotionTranslationType, Locale: locale, TranslationSource: in.Targets[0].TranslationSource}}
		return input, existing
	}
	adopted, existing := adopt("fr", true)
	adoption := preview(adopted)
	if len(adoption.Entries[0].Conflicts) != 0 || adoption.Entries[0].Action != "unchanged" || adoption.Entries[0].TranslationSource.ProvenanceAction != "establish" {
		t.Fatalf("native adoption incorrectly conflicts: %+v", adoption.Entries[0])
	}
	// Quality-only policy changes do not advance article CAS, so their own
	// version must be included in the reviewed preview.
	deadline := time.Date(2037, 1, 1, 0, 0, 0, 0, time.UTC)
	_, err = store.SetArticleQualityPolicy(ctx, QualityPolicyChange{SiteID: promotionTranslationSite, ContentID: existing.ContentID, ActorID: actor, ExpectedVersion: 1, ReviewDueAt: &deadline})
	must(err)
	_, err = store.ApplyContentPromotion(ctx, adopted, uuid.New(), adoption.Fingerprint)
	if !errors.Is(err, ErrPromotionPrecondition) {
		t.Fatal("quality policy drift did not invalidate adoption", err)
	}
	adoption = preview(adopted)
	adoptedReceipt, err := store.ApplyContentPromotion(ctx, adopted, uuid.New(), adoption.Fingerprint)
	must(err)
	if adoptedReceipt.Entries[0].Revision != existing.Revision {
		t.Fatal("metadata-only adoption rewrote article body")
	}
	policy, err = store.ArticleQualityPolicy(ctx, promotionTranslationSite, existing.ContentID, actor)
	must(err)
	if policy.Version != 3 || policy.ReviewDueAt == nil || !policy.ReviewDueAt.Equal(deadline) || policy.SourceContentID == nil || *policy.SourceContentID != anchor.ContentID || policy.SourceRevision != anchor.Revision {
		t.Fatal("adoption overwrote review metadata or lost source acknowledgement")
	}
	withoutPolicy, _ := adopt("de", false)
	wp := preview(withoutPolicy)
	if len(wp.Entries[0].Conflicts) != 0 {
		t.Fatal("adoption without policy failed")
	}
	_, err = store.ApplyContentPromotion(ctx, withoutPolicy, uuid.New(), wp.Fingerprint)
	must(err)
	mismatched, mismatchTarget := adopt("pt", false)
	_, err = store.SetArticleQualityPolicy(ctx, QualityPolicyChange{SiteID: promotionTranslationSite, ContentID: mismatchTarget.ContentID, ActorID: actor, SourceContentID: local.ContentID, SourceRevision: correctedRead.Revision})
	must(err)
	if !slices.Contains(preview(mismatched).Entries[0].Conflicts, "translation_source_policy_mismatch") {
		t.Fatal("different source provenance silently replaced")
	}
	// Incoming shared/copy-once values are not silently stripped or accepted as
	// authority. A normal full v2 export needs an explicit translation projection.
	full := in
	full.Package = export(source)
	full.Package.Entries[0].Document.Values = source.Values
	if !slices.Contains(preview(full).Entries[0].Conflicts, "translation_values_must_be_translated") {
		t.Fatal("nontranslated input silently normalized")
	}
	// A purged deterministic target cannot be recreated after its ordinary
	// promotion link was removed; use the existing native tombstone.
	arID := arWinnerID
	arStatus, err := store.ContentStatus(ctx, promotionTranslationSite, arID)
	must(err)
	arTrash, err := store.Trash(ctx, PublicationChange{SiteID: promotionTranslationSite, ContentID: arID, ActorID: actor, ExpectedVersion: arStatus.Version})
	must(err)
	_, err = store.PurgeTrashedContent(ctx, PurgeContentInput{SiteID: promotionTranslationSite, ContentID: arID, ActorID: actor, ExpectedVersion: arTrash.Version})
	must(err)
	if !slices.Contains(preview(ar).Entries[0].Conflicts, "destination_article_purged") {
		t.Fatal("native purge tombstone was ignored")
	}

	// Source cannot be a destination in the same reviewed batch, even if the
	// caller expects it to remain unchanged.
	selfSource, err := store.CreateDraft(ctx, CreateDraftInput{SiteID: promotionTranslationSourceSite, TypeID: promotionTranslationSourceType, OwnerID: sourceActor, EditorID: sourceActor, Locale: "sv", Title: "Self anchor test", Body: json.RawMessage("[]"), Values: values("Independent sv", "Source copy")})
	must(err)
	self := in
	self.Package = export(selfSource)
	self.Targets = []ContentPromotionTarget{{SourceContentID: selfSource.ContentID, ContentID: anchor.ContentID, TypeID: promotionTranslationType, Locale: "sv", TranslationSource: in.Targets[0].TranslationSource}}
	if !slices.Contains(preview(self).Entries[0].Conflicts, "translation_source_is_batch_destination") {
		t.Fatal("batch source was writable")
	}
	// Role changes wait for the active write's native grant lock, then govern
	// both a new apply and an old metadata receipt replay.
	racing, err := store.CreateSiteUser(ctx, promotionTranslationSite, "translation-racing-admin", "fixture-verifier", UserGrant{Role: "admin"}, false)
	must(err)
	raceOrigin, err := store.CreateDraft(ctx, CreateDraftInput{SiteID: promotionTranslationSourceSite, TypeID: promotionTranslationSourceType, OwnerID: sourceActor, EditorID: sourceActor, Locale: "it", Title: "Independent it", Body: json.RawMessage("[]"), Values: values("Independent it", "Source copy")})
	must(err)
	raceInput := in
	raceInput.ActorID = racing
	raceInput.Package = export(raceOrigin)
	raceInput.Targets = []ContentPromotionTarget{{SourceContentID: raceOrigin.ContentID, TypeID: promotionTranslationType, Locale: "it", TranslationSource: in.Targets[0].TranslationSource}}
	racePlan := preview(raceInput)
	peer, err := Open(ctx, engine, dsn)
	must(err)
	defer peer.Close()
	entered, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	store.provisionHook = func(point string) error {
		if point == "content-promotion:translation-prepared" {
			once.Do(func() {
				close(entered)
				select {
				case <-release:
				case <-ctx.Done():
				}
			})
		}
		return nil
	}
	raceRequest := uuid.New()
	saved := make(chan error, 1)
	go func() {
		_, err := store.ApplyContentPromotion(ctx, raceInput, raceRequest, racePlan.Fingerprint)
		saved <- err
	}()
	<-entered
	revoked := make(chan error, 1)
	go func() {
		revoked <- peer.ChangeSiteUserGrant(ctx, promotionTranslationSite, "translation-racing-admin", UserGrant{Role: "publisher"})
	}()
	select {
	case err := <-revoked:
		t.Fatalf("role mutation crossed held live grant: %v", err)
	case <-time.After(75 * time.Millisecond):
	}
	close(release)
	must(<-saved)
	must(<-revoked)
	store.provisionHook = nil
	_, err = store.ApplyContentPromotion(ctx, raceInput, raceRequest, racePlan.Fingerprint)
	if !errors.Is(err, ErrPromotionForbidden) {
		t.Fatal("revoked edit grant replayed old receipt", err)
	}
	// Retirement of a selected source is not an invitation to choose another
	// member of its language group automatically.
	aux, err := store.CreateDraft(ctx, CreateDraftInput{SiteID: promotionTranslationSite, TypeID: promotionTranslationType, OwnerID: actor, EditorID: actor, Locale: "en", Title: "Retired source", Body: json.RawMessage("[]"), Values: values("Auxiliary", "Auxiliary copy")})
	must(err)
	retiredInput := self
	retiredInput.Targets = slices.Clone(self.Targets)
	retiredInput.Targets[0].ContentID = uuid.Nil
	retiredInput.Targets[0].TranslationSource = &ContentPromotionTranslationSource{ContentID: aux.ContentID, Revision: aux.Revision, Version: aux.Version}
	retiredPlan := preview(retiredInput)
	if len(retiredPlan.Entries[0].Conflicts) != 0 {
		t.Fatal("retirement fixture not initially valid")
	}
	auxTrash, err := store.Trash(ctx, PublicationChange{SiteID: promotionTranslationSite, ContentID: aux.ContentID, ActorID: actor, ExpectedVersion: aux.Version})
	must(err)
	_, err = store.PurgeTrashedContent(ctx, PurgeContentInput{SiteID: promotionTranslationSite, ContentID: aux.ContentID, ActorID: actor, ExpectedVersion: auxTrash.Version})
	must(err)
	_, err = store.ApplyContentPromotion(ctx, retiredInput, uuid.New(), retiredPlan.Fingerprint)
	if !errors.Is(err, ErrPromotionPrecondition) {
		t.Fatal("retired source silently followed another edition", err)
	}
	// Hidden/read-only copy policy must not be bypassed by seeding.
	roles, err := json.Marshal([]string{"admin"})
	must(err)
	fields[1].EditRoles = FieldEditRoles(roles)
	fields[1].HideWhenRestricted = true
	schemaPlan := preview(in)
	_, err = store.UpdateTypeSchema(ctx, TypeDefinition{SiteID: promotionTranslationSite, TypeID: promotionTranslationType, Namespace: "contract", Key: "article", Label: "Native translations", Fields: fields}, 1)
	must(err)
	_, err = store.ApplyContentPromotion(ctx, in, uuid.New(), schemaPlan.Fingerprint)
	if !errors.Is(err, ErrPromotionPrecondition) {
		t.Fatal("schema policy drift did not invalidate reviewed plan", err)
	}
	_, err = store.UpdateTypeSchema(ctx, TypeDefinition{SiteID: promotionTranslationSourceSite, TypeID: promotionTranslationSourceType, Namespace: "contract", Key: "article", Label: "Source", Fields: fields}, 1)
	must(err)
	hiddenSource, err := store.CreateDraft(ctx, CreateDraftInput{SiteID: promotionTranslationSourceSite, TypeID: promotionTranslationSourceType, OwnerID: sourceActor, EditorID: sourceActor, Locale: "nb", Title: "Hidden policy test", Body: json.RawMessage("[]"), Values: values("Résumé", "Source copy")})
	must(err)
	hidden := in
	hidden.Package = export(hiddenSource)
	hidden.Targets = []ContentPromotionTarget{{SourceContentID: hiddenSource.ContentID, TypeID: promotionTranslationType, Locale: "nb", TranslationSource: in.Targets[0].TranslationSource}}
	editor, err := store.CreateSiteUser(ctx, promotionTranslationSite, "translation-promotion-editor", "fixture-verifier", UserGrant{Role: "editor"}, false)
	must(err)
	hidden.ActorID = editor
	if _, err := store.PlanContentPromotion(ctx, hidden); !errors.Is(err, ErrPromotionForbidden) {
		t.Fatal("hidden copy-once anchor value was copied", err)
	}
	must(store.provisionPoint("content-promotion:translation-contract-complete"))
}

func TestContentPromotionTranslationRestored(t *testing.T) {
	ctx, store, _, _ := contractStore(t, true)
	id := uuid.NewSHA1(promotionTranslationSite, []byte("content-promotion:"+promotionTranslationSourceSite.String()+":"+promotionTranslationSourceArticle.String()))
	status, err := store.ContentStatus(ctx, promotionTranslationSite, id)
	if err != nil {
		t.Fatal(err)
	}
	snapshot, err := store.GetRevision(ctx, id, promotionTranslationType, status.DraftRevision)
	if err != nil {
		t.Fatal(err)
	}
	anchor, err := store.GetRevision(ctx, promotionTranslationAnchor, promotionTranslationType, 1)
	if err != nil {
		t.Fatal(err)
	}
	if snapshot.TranslationGroupID != anchor.TranslationGroupID || snapshot.SharedEditionID != anchor.SharedEditionID || snapshot.Title != "Виправлена назва" {
		t.Fatal("native restore lost language grouping or retained shared edition")
	}
	var copied bool
	for _, value := range snapshot.Values {
		if value.FieldID == promotionTranslationFields[1].ID && value.Text != nil && *value.Text == "Destination copy-once correction" {
			copied = true
		}
	}
	if !copied {
		t.Fatal("native restore lost the destination-owned copy-once value")
	}
	var receipts int
	if err := store.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM content_promotion_receipts").Scan(&receipts); err != nil || receipts < 3 {
		t.Fatal("native restore lost generic promotion receipts", err)
	}
}

func TestContentPromotionTranslationBudgetContract(t *testing.T) {
	ctx, store, _, _ := contractStore(t, false)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	site, sourceSite, typ, sourceType := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	actor, err := store.CreateSiteUser(ctx, site, "translation-budget-owner", "fixture-verifier", UserGrant{Role: "admin"}, true)
	must(err)
	sourceActor, err := store.CreateSiteUser(ctx, sourceSite, "translation-budget-source", "fixture-verifier", UserGrant{Role: "admin"}, true)
	must(err)
	shared, copyField, summary := uuid.New(), uuid.New(), uuid.New()
	fields := []FieldDefinition{{ID: shared, Key: "topic", Kind: "text", Required: true, TranslationPolicy: TranslationShared}, {ID: copyField, Key: "copy", Kind: "text", TranslationPolicy: TranslationCopyOnce}, {ID: summary, Key: "summary", Kind: "text"}}
	for _, d := range []TypeDefinition{{SiteID: site, TypeID: typ, Namespace: "budget", Key: "article", Label: "Budget", Fields: fields}, {SiteID: sourceSite, TypeID: sourceType, Namespace: "budget", Key: "article", Label: "Source", Fields: fields}} {
		must(store.ProvisionType(ctx, d))
	}
	values := func(copy, label string) []FieldValue {
		return []FieldValue{{ID: uuid.New(), FieldID: shared, Kind: "text", State: "scalar", Text: new("one.topic")}, {ID: uuid.New(), FieldID: copyField, Kind: "text", State: "scalar", Ordinal: 1, Text: new(copy)}, {ID: uuid.New(), FieldID: summary, Kind: "text", State: "scalar", Ordinal: 2, Text: new(label)}}
	}
	// Raw source text across 29 copies fits16MiB, but native HTML-safe JSON
	// escaping does not. Admission must count actual encoded field documents.
	large := strings.Repeat("<", 500<<10)
	anchor, err := store.CreateDraft(ctx, CreateDraftInput{SiteID: site, TypeID: typ, OwnerID: actor, EditorID: actor, Locale: "en", Title: "Budget anchor", Body: json.RawMessage("[]"), Values: values(large, "Anchor")})
	must(err)
	locales := []string{"ar", "bg", "cs", "da", "de", "el", "es", "fa", "fi", "fr", "he", "hr", "hu", "id", "it", "ja", "ko", "nb", "nl", "pl", "pt", "ro", "sk", "sv", "th", "tr", "uk", "vi", "zh"}
	selections := make([]ContentPackageSelection, 0, len(locales))
	for _, locale := range locales {
		draft, err := store.CreateDraft(ctx, CreateDraftInput{SiteID: sourceSite, TypeID: sourceType, OwnerID: sourceActor, EditorID: sourceActor, Locale: locale, Title: "Independent " + locale, Body: json.RawMessage("[]"), Values: values("Source copy", locale)})
		must(err)
		selections = append(selections, ContentPackageSelection{ContentID: draft.ContentID, Revision: 1})
	}
	artifact, err := store.ExportContentPackage(ctx, sourceSite, sourceActor, selections)
	must(err)
	input := ContentPromotionInput{SiteID: site, ActorID: actor, Package: artifact}
	for i := range input.Package.Entries {
		entry := &input.Package.Entries[i]
		entry.Document.Values = filterTranslationValues(entry.Document.Values, translationPolicies(fields), TranslationTranslated, true)
		input.Targets = append(input.Targets, ContentPromotionTarget{SourceContentID: entry.ContentID, TypeID: typ, Locale: entry.Locale, TranslationSource: &ContentPromotionTranslationSource{ContentID: anchor.ContentID, Revision: anchor.Revision, Version: anchor.Version}})
	}
	plan, err := store.PlanContentPromotion(ctx, input)
	must(err)
	limited := slices.ContainsFunc(plan.Entries, func(item ContentPromotionItem) bool {
		return slices.Contains(item.Conflicts, "translation_materialization_limit")
	})
	if !limited {
		t.Fatal("same-anchor field amplification escaped aggregate budget")
	}
	_, err = store.ApplyContentPromotion(ctx, input, uuid.New(), plan.Fingerprint)
	if !errors.Is(err, ErrPromotionConflict) {
		t.Fatal("over-budget group was applied", err)
	}
	count := func() int {
		t.Helper()
		var n int
		must(store.db.QueryRowContext(ctx, store.bind("SELECT COUNT(*) FROM content_items WHERE site_id=?"), store.id(site)).Scan(&n))
		return n
	}
	if count() != 1 {
		t.Fatal("over-budget apply partially created editions")
	}
	anchor, err = store.SaveDraft(ctx, SaveDraftInput{ContentID: anchor.ContentID, TypeID: typ, EditorID: actor, ExpectedVersion: anchor.Version, Title: anchor.Title, Body: anchor.Body, Values: values("Small shared seed", "Anchor")})
	must(err)
	for i := range input.Targets {
		input.Targets[i].TranslationSource = &ContentPromotionTranslationSource{ContentID: anchor.ContentID, Revision: anchor.Revision, Version: anchor.Version}
	}
	plan, err = store.PlanContentPromotion(ctx, input)
	must(err)
	if slices.ContainsFunc(plan.Entries, func(item ContentPromotionItem) bool { return len(item.Conflicts) != 0 }) {
		t.Fatal("bounded thirty-language group refused")
	}
	receipt, err := store.ApplyContentPromotion(ctx, input, uuid.New(), plan.Fingerprint)
	must(err)
	if len(receipt.Entries) != 29 || count() != 30 {
		t.Fatal("bounded native group incomplete")
	}
	for _, item := range receipt.Entries {
		snapshot, err := store.GetRevision(ctx, item.ContentID, typ, item.Revision)
		must(err)
		if snapshot.TranslationGroupID != anchor.TranslationGroupID || snapshot.SharedEditionID != anchor.SharedEditionID {
			t.Fatal("thirty-language batch split native groups or shared editions")
		}
	}
}

func TestContentPromotionTranslationReferencesContract(t *testing.T) {
	ctx, store, _, _ := contractStore(t, false)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	site, sourceSite, typ, sourceType := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	actor, err := store.CreateSiteUser(ctx, site, "translation-reference-owner", "fixture-verifier", UserGrant{Role: "admin"}, true)
	must(err)
	sourceActor, err := store.CreateSiteUser(ctx, sourceSite, "translation-reference-source", "fixture-verifier", UserGrant{Role: "admin"}, true)
	must(err)
	articleField, mediaField, summary := uuid.New(), uuid.New(), uuid.New()
	fields := []FieldDefinition{{ID: articleField, Key: "related", Kind: "reference", ReferenceEditor: "article", TranslationPolicy: TranslationCopyOnce}, {ID: mediaField, Key: "image", Kind: "reference", ReferenceEditor: "image", TranslationPolicy: TranslationCopyOnce}, {ID: summary, Key: "summary", Kind: "text"}}
	for _, d := range []TypeDefinition{{SiteID: site, TypeID: typ, Namespace: "reference", Key: "article", Label: "References", Fields: fields}, {SiteID: sourceSite, TypeID: sourceType, Namespace: "reference", Key: "article", Label: "Source", Fields: fields}} {
		must(store.ProvisionType(ctx, d))
	}
	related, err := store.CreateDraft(ctx, CreateDraftInput{SiteID: site, TypeID: typ, OwnerID: actor, EditorID: actor, Locale: "en", Title: "Destination reference", Body: json.RawMessage("[]")})
	must(err)
	image, err := store.RegisterPrivateFileVersion(ctx, site, PrivateFileVersion{Checksum: strings.Repeat("b", 64), Size: 4, ContentType: "image/png", Name: "native-private.png"})
	must(err)
	anchor, err := store.CreateDraft(ctx, CreateDraftInput{SiteID: site, TypeID: typ, OwnerID: actor, EditorID: actor, Locale: "en", Title: "Reference source", Body: json.RawMessage("[]"), Values: []FieldValue{{ID: uuid.New(), FieldID: articleField, Kind: "reference", State: "scalar", Reference: &related.ContentID}, {ID: uuid.New(), FieldID: mediaField, Kind: "reference", State: "scalar", Ordinal: 1, Reference: &image.ID}}})
	must(err)
	source := func(locale string) Snapshot {
		t.Helper()
		draft, err := store.CreateDraft(ctx, CreateDraftInput{SiteID: sourceSite, TypeID: sourceType, OwnerID: sourceActor, EditorID: sourceActor, Locale: locale, Title: "Independent " + locale, Body: json.RawMessage("[]"), Values: []FieldValue{{ID: uuid.New(), FieldID: summary, Kind: "text", State: "scalar", Text: new(locale)}}})
		must(err)
		return draft
	}
	input := func(source Snapshot) ContentPromotionInput {
		artifact, err := store.ExportContentPackage(ctx, sourceSite, sourceActor, []ContentPackageSelection{{ContentID: source.ContentID, Revision: 1}})
		must(err)
		return ContentPromotionInput{SiteID: site, ActorID: actor, Package: artifact, Targets: []ContentPromotionTarget{{SourceContentID: source.ContentID, TypeID: typ, Locale: sourceLocaleForTest(t, store, ctx, sourceSite, source.ContentID), TranslationSource: &ContentPromotionTranslationSource{ContentID: anchor.ContentID, Revision: anchor.Revision, Version: anchor.Version}}}}
	}
	uk := input(source("uk"))
	editor, err := store.CreateSiteUser(ctx, site, "translation-reference-editor", "fixture-verifier", UserGrant{Role: contentWriterRole(t, ctx, store, site)}, false)
	must(err)
	denied := uk
	denied.ActorID = editor
	plan, err := store.PlanContentPromotion(ctx, denied)
	must(err)
	if !slices.Contains(plan.Entries[0].Conflicts, "translation_seed_reference_unavailable") {
		t.Fatal("private-media selection inherited from source owner")
	}
	plan, err = store.PlanContentPromotion(ctx, uk)
	must(err)
	if len(plan.Entries[0].Conflicts) != 0 {
		t.Fatal("eligible operator reference selection refused")
	}
	receipt, err := store.ApplyContentPromotion(ctx, uk, uuid.New(), plan.Fingerprint)
	must(err)
	snap, err := store.GetRevision(ctx, receipt.Entries[0].ContentID, typ, 1)
	must(err)
	seenArticle, seenMedia := false, false
	for _, v := range snap.Values {
		if v.FieldID == articleField && v.Reference != nil && *v.Reference == related.ContentID {
			seenArticle = true
		}
		if v.FieldID == mediaField && v.Reference != nil && *v.Reference == image.ID {
			seenMedia = true
		}
	}
	if !seenArticle || !seenMedia {
		t.Fatal("native destination references did not survive seeding")
	}
	_, err = store.Trash(ctx, PublicationChange{SiteID: site, ContentID: related.ContentID, ActorID: actor, ExpectedVersion: related.Version})
	must(err)
	unavailable := input(source("ar"))
	plan, err = store.PlanContentPromotion(ctx, unavailable)
	must(err)
	if !slices.Contains(plan.Entries[0].Conflicts, "translation_seed_reference_unavailable") {
		t.Fatal("new edition copied unavailable article reference")
	}
}

func sourceLocaleForTest(t *testing.T, store *Store, ctx context.Context, site, id uuid.UUID) string {
	t.Helper()
	status, err := store.ContentStatus(ctx, site, id)
	if err != nil {
		t.Fatal(err)
	}
	return status.Locale
}

// A cached source is not authority to recreate its last, concurrently purged
// language group. The reviewed apply must fail before any destination writes.
func TestContentPromotionTranslationRetirementContract(t *testing.T) {
	ctx, store, engine, dsn := contractStore(t, false)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	site, originSite, typ, originType := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	actor, err := store.CreateSiteUser(ctx, site, "retirement-importer", "fixture-verifier", UserGrant{Role: "admin"}, true)
	must(err)
	operator, err := store.CreateSiteUser(ctx, site, "retirement-operator", "fixture-verifier", UserGrant{Role: "admin"}, false)
	must(err)
	originActor, err := store.CreateSiteUser(ctx, originSite, "retirement-origin", "fixture-verifier", UserGrant{Role: "admin"}, true)
	must(err)
	for _, definition := range []TypeDefinition{{SiteID: site, TypeID: typ, Namespace: "contract", Key: "article", Label: "Articles"}, {SiteID: originSite, TypeID: originType, Namespace: "contract", Key: "article", Label: "Articles"}} {
		must(store.ProvisionType(ctx, definition))
	}
	anchor, err := store.CreateDraft(ctx, CreateDraftInput{SiteID: site, TypeID: typ, OwnerID: operator, EditorID: operator, Locale: "en", Title: "Retiring anchor", Body: json.RawMessage("[]")})
	must(err)
	origin, err := store.CreateDraft(ctx, CreateDraftInput{SiteID: originSite, TypeID: originType, OwnerID: originActor, EditorID: originActor, Locale: "uk", Title: "Independent edition", Body: json.RawMessage("[]")})
	must(err)
	artifact, err := store.ExportContentPackage(ctx, originSite, originActor, []ContentPackageSelection{{ContentID: origin.ContentID, Revision: origin.Revision}})
	must(err)
	input := ContentPromotionInput{SiteID: site, ActorID: actor, Package: artifact, Targets: []ContentPromotionTarget{{SourceContentID: origin.ContentID, TypeID: typ, Locale: "uk", TranslationSource: &ContentPromotionTranslationSource{ContentID: anchor.ContentID, Revision: anchor.Revision, Version: anchor.Version}}}}
	plan, err := store.PlanContentPromotion(ctx, input)
	must(err)
	if len(plan.Entries[0].Conflicts) != 0 {
		t.Fatal("invalid initial retirement plan")
	}
	peer, err := Open(ctx, engine, dsn)
	must(err)
	defer peer.Close()
	entered, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	store.provisionHook = func(point string) error {
		if point == "content-promotion:translation-before-item-locks" {
			once.Do(func() {
				close(entered)
				select {
				case <-release:
				case <-ctx.Done():
				}
			})
		}
		return nil
	}
	defer func() { store.provisionHook = nil }()
	request := uuid.New()
	applied := make(chan error, 1)
	go func() { _, err := store.ApplyContentPromotion(ctx, input, request, plan.Fingerprint); applied <- err }()
	select {
	case <-entered:
	case <-ctx.Done():
		t.Fatal("prelock checkpoint not reached")
	}
	trash, err := peer.Trash(ctx, PublicationChange{SiteID: site, ContentID: anchor.ContentID, ActorID: operator, ExpectedVersion: anchor.Version})
	if err == nil {
		_, err = peer.PurgeTrashedContent(ctx, PurgeContentInput{SiteID: site, ContentID: anchor.ContentID, ActorID: operator, ExpectedVersion: trash.Version})
	}
	close(release)
	must(err)
	if err := <-applied; !errors.Is(err, ErrPromotionPrecondition) {
		t.Fatal("retired source did not invalidate reviewed plan", err)
	}
	var count int
	for _, query := range []string{"SELECT COUNT(*) FROM content_items WHERE site_id=?", "SELECT COUNT(*) FROM content_promotion_links WHERE site_id=?", "SELECT COUNT(*) FROM content_promotion_receipts WHERE site_id=?", "SELECT COUNT(*) FROM translation_groups WHERE site_id=?"} {
		must(store.db.QueryRowContext(ctx, store.bind(query), store.id(site)).Scan(&count))
		if count != 0 {
			t.Fatal("retirement conflict left destination state")
		}
	}
}
