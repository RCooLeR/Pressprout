package storage

import (
	"crypto/sha256"
	"database/sql"
	"errors"
	"github.com/google/uuid"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestMediaMetadataWriteAuthorityCASAndReceipt(t *testing.T) {
	ctx, s, _, _ := contractStore(t, false)
	site := uuid.New()
	owner := analyticsOperationSession(t, s, site, "media-write-owner", UserGrant{Role: "admin"}, true)
	reader := analyticsOperationSession(t, s, site, "media-write-reader", UserGrant{Role: contentWriterRole(t, ctx, s, site)}, false)
	image := registerEditorialTestMedia(t, ctx, s, site, uuid.Nil, "Private image", "image/png")
	other := registerEditorialTestMedia(t, ctx, s, site, uuid.Nil, "Native image", "image/png")
	foreign := registerEditorialTestMedia(t, ctx, s, uuid.New(), uuid.Nil, "Foreign image", "image/png")
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	a := OperationAuthority(owner)
	native, err := s.SetImageDescription(ctx, site, other.ID, 0, "  Library description  ")
	must(err)
	first, err := s.WriteOperationImageDescription(ctx, a, image.ID, 0, "  Library description  ")
	must(err)
	if first.Description != native || first.Revision != 1 || !first.Release.Committed() {
		t.Fatal("description parity")
	}
	noop, err := s.WriteOperationImageDescription(ctx, a, image.ID, 1, " Library description ")
	must(err)
	if noop.Revision != 1 {
		t.Fatal("no-op changed revision")
	}
	stale, err := s.WriteOperationImageDescription(ctx, a, image.ID, 0, "stale")
	must(err)
	if !stale.Conflict || stale.Revision != 1 || stale.Release.Committed() {
		t.Fatal("stale description accepted")
	}
	cleared, err := s.WriteOperationImageDescription(ctx, a, image.ID, 1, "")
	must(err)
	if cleared.Revision != 2 || cleared.Description.Description != "" || first.Description.Description != "Library description" {
		t.Fatal("committed description replaced")
	}
	var count int
	must(s.db.QueryRowContext(ctx, s.bind("SELECT COUNT(*) FROM image_description_terms WHERE site_id=? AND version_id=?"), s.id(site), s.id(image.ID)).Scan(&count))
	if count != 0 {
		t.Fatal("search terms survived clear")
	}
	must(s.FenceOperationRelease(ctx, first.Release))
	if _, err = s.WriteOperationImageDescription(ctx, OperationAuthority(reader), image.ID, 2, "denied"); !errors.Is(err, ErrForbidden) {
		t.Fatal("editor accepted", err)
	}
	if _, err = s.WriteOperationImageDescription(ctx, a, foreign.ID, 0, "denied"); !errors.Is(err, ErrNotFound) {
		t.Fatal("foreign version accepted", err)
	}
	staleEpoch := a
	staleEpoch.ExpectedEpoch = uuid.New()
	if _, err = s.WriteOperationImageDescription(ctx, staleEpoch, image.ID, 2, "denied"); !errors.Is(err, ErrRestoreMaintenance) {
		t.Fatal("stale recovery accepted", err)
	}
	until := time.Date(2031, 1, 2, 3, 4, 5, 123456000, time.FixedZone("offset", 3600))
	terms := MediaRightsTerms{Creator: "Author", Credit: "Credit", License: "License", Source: "https://fixture.invalid/rights", UseScope: "Editorial", ExpiresAt: &until}
	rights, err := s.WriteOperationMediaRights(ctx, a, image.ID, 0, "UA", terms)
	must(err)
	direct, err := s.SaveMediaVersionRights(ctx, SaveMediaRightsInput{SiteID: site, VersionID: other.ID, ActorID: owner.ActorID, Territory: "UA", MediaRightsTerms: terms})
	must(err)
	if rights.Rights.Creator != direct.Creator || rights.Rights.Revision != direct.Revision || rights.Rights.ChangedBy != owner.ActorID || !rights.Rights.ExpiresAt.Equal(*direct.ExpiresAt) {
		t.Fatal("rights native parity")
	}
	var writes [2]OperationMediaMetadataWriteResult
	var errs [2]error
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := range writes {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			v := terms
			v.Credit = []string{"one", "two"}[i]
			writes[i], errs[i] = s.WriteOperationMediaRights(ctx, a, image.ID, 1, "UA", v)
		}(i)
	}
	close(start)
	wg.Wait()
	if errs[0] != nil || errs[1] != nil || writes[0].Conflict == writes[1].Conflict {
		t.Fatalf("CAS race %+v %v", writes, errs)
	}
	history, err := s.MediaRightsHistory(ctx, site, image.ID, "UA", 0, 10)
	must(err)
	if len(history) != 2 || rights.Rights.Credit != "Credit" {
		t.Fatal("history/immutable receipt")
	}
	// A key narrowed to a language changes only its owner's uploads and never rights.
	scoped, err := s.CreatePersonalKey(ctx, owner, "restricted", PersonalKeyPolicy{Locale: "en", Capabilities: keyCapabilities([]string{"setImageDescription", "saveMediaRights"}), ExpiresAt: s.now().Add(time.Hour)})
	must(err)
	scopedID, scopedDigest, err := ParsePersonalKeyCredential(scoped.Credential)
	must(err)
	restricted := OperationAuthority{Kind: EditorialPersonalKey, SiteID: site, ActorID: owner.ActorID, ExpectedEpoch: owner.ExpectedEpoch, KeyID: scopedID, KeyDigest: scopedDigest, KeyVersion: scoped.Key.Version, Operation: "setImageDescription"}
	if _, err = s.WriteOperationImageDescription(ctx, restricted, image.ID, 2, "Scoped"); !errors.Is(err, ErrForbidden) {
		t.Fatal("scoped key changed a picture of somebody else", err)
	}
	restricted.Operation = "saveMediaRights"
	if _, err = s.WriteOperationMediaRights(ctx, restricted, image.ID, 0, "GLOBAL", terms); err == nil {
		t.Fatal("scoped key changed rights")
	}
	issued, err := s.CreatePersonalKey(ctx, owner, "description-only", PersonalKeyPolicy{Capabilities: keyCapabilities([]string{"setImageDescription"}), ExpiresAt: s.now().Add(time.Hour)})
	must(err)
	id, digest, err := ParsePersonalKeyCredential(issued.Credential)
	must(err)
	key := OperationAuthority{Kind: EditorialPersonalKey, SiteID: site, ActorID: owner.ActorID, ExpectedEpoch: owner.ExpectedEpoch, KeyID: id, KeyDigest: digest, KeyVersion: issued.Key.Version, Operation: "setImageDescription"}
	keyed, err := s.WriteOperationImageDescription(ctx, key, image.ID, 2, "Keyed")
	must(err)
	if _, err = s.WriteOperationMediaRights(ctx, key, image.ID, 0, "GLOBAL", terms); !errors.Is(err, ErrEditorialCredentials) {
		t.Fatal("description consent widened", err)
	}
	_, err = s.RevokePersonalKey(ctx, owner, id, issued.Key.Version)
	must(err)
	if err = s.FenceOperationRelease(ctx, keyed.Release); !errors.Is(err, ErrEditorialCredentials) {
		t.Fatal("revoked receipt released", err)
	}
	config, err := s.ConfigureRemoteMCP(ctx, site, 0, true, sha256.Sum256([]byte("media-write-fixture")))
	must(err)
	oauth := issueAnalyticsOAuth(t, ctx, s, owner, config, "saveMediaRights")
	remote, err := s.LookupRemoteMCPOperation(ctx, oauth.authority, "saveMediaRights")
	must(err)
	remote.ActorID = uuid.Nil
	byOAuth, err := s.WriteOperationMediaRights(ctx, remote, image.ID, 0, "GLOBAL", terms)
	must(err)
	if byOAuth.Rights.ChangedBy != owner.ActorID {
		t.Fatal("OAuth actor was not actual consenting owner")
	}
}

func TestMediaMetadataUnknownCommitContract(t *testing.T) {
	ctx, s, engine, dsn := contractStore(t, false)
	site := uuid.New()
	owner := analyticsOperationSession(t, s, site, "media-ack-owner", UserGrant{Role: "admin"}, true)
	image := registerEditorialTestMedia(t, ctx, s, site, uuid.Nil, "Image", "image/png")
	connector, err := openConnector(s.engine, dsn, false)
	if err != nil {
		t.Fatal(err)
	}
	var commits atomic.Int32
	db := sql.OpenDB(navigationAckConnector{Connector: connector, commits: &commits})
	wrapped, err := Open(ctx, engine, dsn)
	if err != nil {
		t.Fatal(err)
	}
	if err = wrapped.db.Close(); err != nil {
		t.Fatal(err)
	}
	wrapped.db = db
	defer wrapped.Close()
	result, err := wrapped.WriteOperationImageDescription(ctx, OperationAuthority(owner), image.ID, 0, "Durable")
	if !errors.Is(err, ErrWriteOutcomeUnknown) || !errors.Is(err, navigationCommitAckLost) || commits.Load() != 1 || result.Release.Committed() {
		t.Fatalf("description lost ACK: %d %v", commits.Load(), err)
	}
	description, err := s.GetImageDescription(ctx, site, image.ID)
	if err != nil || description.Revision != 1 || description.Description != "Durable" {
		t.Fatal("durable description", err)
	}
	commits.Store(0)
	result, err = wrapped.WriteOperationMediaRights(ctx, OperationAuthority(owner), image.ID, 0, "GLOBAL", MediaRightsTerms{Credit: "Durable"})
	if !errors.Is(err, ErrWriteOutcomeUnknown) || commits.Load() != 1 || result.Release.Committed() {
		t.Fatalf("rights lost ACK: %d %v", commits.Load(), err)
	}
	history, err := s.MediaRightsHistory(ctx, site, image.ID, "GLOBAL", 0, 10)
	if err != nil || len(history) != 1 || history[0].Credit != "Durable" {
		t.Fatal("durable rights", err)
	}
}
