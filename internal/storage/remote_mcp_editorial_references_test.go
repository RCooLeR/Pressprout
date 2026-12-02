package storage

import (
	"crypto/sha256"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestRemoteMCPEditorialReferencesContract(t *testing.T) {
	ctx, store, _, _ := contractStore(t, false)
	store.now = func() time.Time { return sharedMCPClock }
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	actor, err := store.CreateSiteUser(ctx, contractSite, "mcp-reference-owner", "fixture-verifier", UserGrant{Role: "admin"}, true)
	must(err)
	digest := sha256.Sum256([]byte(uuid.NewString()))
	must(store.CreateUserSession(ctx, contractSite, actor, 1, digest, sharedMCPClock.Add(time.Hour)))
	session := EditorialAuthority{Kind: EditorialSession, SiteID: contractSite, ActorID: actor, SessionDigest: digest}
	articleField, imageField := uuid.New(), uuid.New()
	must(store.ProvisionType(ctx, TypeDefinition{SiteID: contractSite, TypeID: contractType, Namespace: "reference", Key: "article", Label: "Article", Fields: []FieldDefinition{{ID: articleField, Key: "related", Kind: "reference", ReferenceEditor: "article"}, {ID: imageField, Key: "image", Kind: "reference", ReferenceEditor: "image"}}}))
	target, err := store.CreateDraft(ctx, CreateDraftInput{SiteID: contractSite, TypeID: contractType, OwnerID: actor, EditorID: actor, Locale: "en", Title: "Other target", Body: []byte("[]")})
	must(err)
	image, err := store.RegisterPrivateFileVersion(ctx, contractSite, PrivateFileVersion{Checksum: strings.Repeat("1", 64), Size: 1, ContentType: "image/png", Name: "Private reference fixture"})
	must(err)
	initial := []FieldValue{{ID: uuid.New(), FieldID: articleField, Kind: "reference", State: "scalar", Reference: &target.ContentID}, {ID: uuid.New(), FieldID: imageField, Kind: "reference", State: "scalar", Reference: &image.ID, Ordinal: 1}}
	source, err := store.CreateDraft(ctx, CreateDraftInput{SiteID: contractSite, TypeID: contractType, OwnerID: actor, EditorID: actor, Locale: "en", Title: "Selected article", Body: []byte("[]"), Values: initial, CanSelectPrivateMedia: true})
	must(err)
	config, err := store.ConfigureRemoteMCP(ctx, contractSite, 0, true, sha256.Sum256([]byte("reference configuration")))
	must(err)
	fixture := issueSharedMCPFixture(t, ctx, store, session, source.ContentID, config, EditorialMCPScope{ShareFullRead: true, ShareSave: true}, [32]byte{})
	authority := sharedMCPNativeAuthority(t, store, fixture, PersonalKeySave)
	unchanged, err := store.SaveEditorialDraft(ctx, authority, EditorialDraftChange{ContentID: source.ContentID, ExpectedVersion: 1, Title: "Retained references", Body: []byte("[]"), Values: initial})
	must(err)
	must(store.FenceEditorialDraftRelease(ctx, unchanged.Release))
	for _, tc := range []struct {
		field uuid.UUID
		want  error
	}{{articleField, ErrArticleReferenceUnavailable}, {imageField, ErrMediaReferenceUnavailable}} {
		changed := slices.Clone(initial)
		for i := range changed {
			if changed[i].FieldID == tc.field {
				changed[i].ID = uuid.New()
			}
		}
		_, err := store.SaveEditorialDraft(ctx, authority, EditorialDraftChange{ContentID: source.ContentID, ExpectedVersion: 2, Title: "New unauthorized occurrence", Body: []byte("[]"), Values: changed})
		if !errors.Is(err, tc.want) {
			t.Fatal("delegated save widened reference selection", err)
		}
	}
	after, err := store.ReadEditorialDraft(ctx, authority, source.ContentID)
	must(err)
	if after.Status.Version != 2 || len(after.Snapshot.Values) != 2 {
		t.Fatal("rejected reference write changed native draft or grant")
	}
}
