package storage

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestPrivateBlobReleaseContract(t *testing.T) {
	ctx, store, _, _ := contractStore(t, false)
	now := time.Now().UTC().Truncate(time.Microsecond)
	store.now = func() time.Time { return now }
	original, renditionA, renditionB, orphan := strings.Repeat("1", 64), strings.Repeat("2", 64), strings.Repeat("3", 64), strings.Repeat("4", 64)
	file, err := store.RegisterPrivateFileVersion(ctx, contractSite, PrivateFileVersion{Checksum: original, Size: 10, ContentType: "image/png", Name: "photo.png"})
	if err != nil {
		t.Fatal(err)
	}
	// A second site keeps its own version of the same bytes.
	otherSite := uuid.New()
	if _, err := store.RegisterPrivateFileVersion(ctx, otherSite, PrivateFileVersion{Checksum: original, Size: 10, ContentType: "image/png", Name: "copy.png"}); err != nil {
		t.Fatal(err)
	}
	if err := store.SetFeaturedRendition(ctx, contractSite, file.ID, &FeaturedRendition{Checksum: renditionA, Size: 5, Width: 2, Height: 2, MediaType: "image/jpeg"}); err != nil {
		t.Fatal(err)
	}
	states := func() map[string]PrivateBlobState {
		t.Helper()
		got, err := store.PrivateBlobStates(ctx, []string{original, renditionA, renditionB, orphan})
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	got := states()
	if !got[original].Referenced || !got[renditionA].Referenced || got[renditionB].Referenced || got[orphan].Referenced ||
		got[original].ReleasedAt != nil || got[renditionA].ReleasedAt != nil {
		t.Fatalf("initial states %+v", got)
	}
	// Replacing a rendition releases the old bytes.
	later := now.Add(time.Minute)
	store.now = func() time.Time { return later }
	if err := store.SetFeaturedRendition(ctx, contractSite, file.ID, &FeaturedRendition{Checksum: renditionB, Size: 5, Width: 2, Height: 2, MediaType: "image/jpeg"}); err != nil {
		t.Fatal(err)
	}
	got = states()
	if got[renditionA].Referenced || got[renditionA].ReleasedAt == nil || !got[renditionA].ReleasedAt.Equal(later) || !got[renditionB].Referenced {
		t.Fatalf("after replacing the rendition %+v", got)
	}
	// Deleting the file releases its original and current rendition; the
	// other site still references the original.
	if err := store.DeleteMediaFile(ctx, contractSite, file.FileID); err != nil {
		t.Fatal(err)
	}
	got = states()
	if !got[original].Referenced || got[original].ReleasedAt == nil || got[renditionB].Referenced || got[renditionB].ReleasedAt == nil {
		t.Fatalf("after deleting the file %+v", got)
	}
	if used, err := store.SiteBlobReferenced(ctx, contractSite, original); err != nil || used {
		t.Fatalf("site reference after delete: %v %v", used, err)
	}
	if used, err := store.SiteBlobReferenced(ctx, otherSite, original); err != nil || !used {
		t.Fatalf("other site reference: %v %v", used, err)
	}
	if used, err := store.PrivateBlobReferenced(ctx, original); err != nil || !used {
		t.Fatalf("installation reference: %v %v", used, err)
	}
	// A first observation starts the clock; a later one keeps it.
	observed := now.Add(-time.Hour)
	if err := store.ObservePrivateBlobs(ctx, []string{orphan, renditionB}, observed); err != nil {
		t.Fatal(err)
	}
	if err := store.ObservePrivateBlobs(ctx, []string{orphan}, now.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	got = states()
	if !got[orphan].ReleasedAt.Equal(observed) || !got[renditionB].ReleasedAt.Equal(later) {
		t.Fatalf("observations %+v", got)
	}
	if err := store.ForgetPrivateBlobReleases(ctx, map[string]time.Time{orphan: observed.Add(-time.Second), original: *got[original].ReleasedAt}); err != nil {
		t.Fatal(err)
	}
	if got = states(); got[orphan].ReleasedAt == nil || got[original].ReleasedAt == nil {
		t.Fatal("forgot a newer or still referenced release")
	}
	if err := store.ForgetPrivateBlobReleases(ctx, map[string]time.Time{orphan: observed}); err != nil {
		t.Fatal(err)
	}
	if got = states(); got[orphan].ReleasedAt != nil {
		t.Fatalf("forgotten release %+v", got[orphan])
	}
	if _, err := store.PrivateBlobStates(ctx, []string{"not-a-digest"}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("invalid checksum returned %v", err)
	}
	if _, err := store.PrivateBlobStates(ctx, make([]string, MaxPrivateBlobBatch+1)); !errors.Is(err, ErrInvalid) {
		t.Fatalf("oversized batch returned %v", err)
	}
}
