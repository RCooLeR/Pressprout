package storage

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/password"
)

func TestDownloadLogCursor(t *testing.T) {
	at := time.Date(1969, time.July, 20, 20, 17, 40, 123456000, time.UTC)
	cursor := DownloadLogCursor{OccurredAt: at, AuditID: uuid.MustParse("019ab080-0000-7000-8000-0000000000aa")}
	parsed, err := ParseDownloadLogCursor(cursor.String())
	if err != nil || !parsed.OccurredAt.Equal(at) || parsed.AuditID != cursor.AuditID {
		t.Fatalf("cursor round trip %+v, %v", parsed, err)
	}
	for _, raw := range []string{"", "1_", "_" + cursor.AuditID.String(), "01_" + cursor.AuditID.String(),
		"1_" + uuid.Nil.String(), "1-" + cursor.AuditID.String(), "1_" + "019AB080-0000-7000-8000-0000000000AA"} {
		if _, err := ParseDownloadLogCursor(raw); !errors.Is(err, ErrInvalid) {
			t.Fatalf("cursor %q accepted", raw)
		}
	}
	if uuidV7Time(uuid.MustParse("00000000-0000-4000-8000-000000000001")) != nil {
		t.Fatal("a random ID carried a creation time")
	}
	if created := uuidV7Time(uuid.Must(uuid.NewV7())); created == nil || time.Since(*created) > time.Minute {
		t.Fatalf("time-ordered ID time %v", created)
	}
}

// TestDownloadDeskContract covers the operator list, counts, package detail,
// version binding, grants, log and daily counts on one engine.
func TestDownloadDeskContract(t *testing.T) {
	ctx, store, _, _ := contractStore(t, false)
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	digest := func(value string) string {
		sum := sha256.Sum256([]byte(value))
		return hex.EncodeToString(sum[:])
	}
	foreignSite := uuid.New()
	register := func(site uuid.UUID, name string, file uuid.UUID) PrivateFileVersion {
		t.Helper()
		version, err := store.RegisterPrivateFileVersion(ctx, site, PrivateFileVersion{FileID: file,
			Checksum: digest(name + file.String()), Size: int64(len(name)) * 1000, ContentType: "application/pdf", Name: name})
		check(err)
		return version
	}
	guide := register(contractSite, "field-guide.pdf", uuid.Nil)
	guideV2 := register(contractSite, "field-guide-v2.pdf", guide.FileID)
	calendar := register(contractSite, "planting-calendar.pdf", uuid.Nil)
	foreignFile := register(foreignSite, "foreign.pdf", uuid.Nil)
	create := func(label string, versions []uuid.UUID, terms string, expires time.Time) uuid.UUID {
		t.Helper()
		id, err := store.CreateDownloadPackage(ctx, DownloadPackageInput{SiteID: contractSite, Label: label, Versions: versions,
			Terms: terms, ExpiresAt: expires, Quota: 20, DownloadLimit: 3})
		check(err)
		return id
	}
	main := create("Field Guide 100% complete", []uuid.UUID{guide.ID}, "Keep it to yourself.", time.Time{})
	expiring := create("Planting calendar", []uuid.UUID{calendar.ID}, "", time.Now().Add(time.Hour))
	revoked := create("Seed catalogue", []uuid.UUID{calendar.ID}, "", time.Time{})
	_, err := store.CreateDownloadPackage(ctx, DownloadPackageInput{SiteID: foreignSite, Label: "Foreign field guide", Versions: []uuid.UUID{foreignFile.ID}})
	check(err)
	_, err = store.db.ExecContext(ctx, store.bind("UPDATE download_packages SET expires_at=? WHERE site_id=? AND package_id=?"),
		time.Now().UTC().Add(-time.Minute), store.id(contractSite), store.id(expiring))
	check(err)
	check(store.RevokeDownloadPackage(ctx, contractSite, revoked))
	// Version binding: idempotent, bounded, site-scoped and only for open packages.
	check(store.AddDownloadPackageFile(ctx, contractSite, main, guideV2.ID))
	check(store.AddDownloadPackageFile(ctx, contractSite, main, guideV2.ID))
	for name, want := range map[string]struct {
		pack, version uuid.UUID
		err           error
	}{
		"foreign version": {main, foreignFile.ID, ErrNotFound},
		"unknown version": {main, uuid.New(), ErrNotFound},
		"unknown package": {uuid.New(), guide.ID, ErrNotFound},
		"revoked package": {revoked, guide.ID, ErrDownloadPackageClosed},
		"expired package": {expiring, guide.ID, ErrDownloadPackageClosed},
	} {
		if err := store.AddDownloadPackageFile(ctx, contractSite, want.pack, want.version); !errors.Is(err, want.err) {
			t.Fatalf("%s: %v, want %v", name, err, want.err)
		}
	}
	full := create("Full package", []uuid.UUID{guide.ID}, "", time.Time{})
	for i := 1; i < MaxDownloadPackageFiles; i++ {
		check(store.AddDownloadPackageFile(ctx, contractSite, full, register(contractSite, "part-"+strconv.Itoa(i)+".pdf", uuid.Nil).ID))
	}
	if err := store.AddDownloadPackageFile(ctx, contractSite, full, calendar.ID); !errors.Is(err, ErrDownloadPackageFull) {
		t.Fatalf("51st version: %v", err)
	}

	// Two grants on the main package: one completed transfer each on v1 and
	// v2, a HEAD, an unfinished GET and terms accepted on the first grant.
	issue := func(pack, version uuid.UUID, key string) (DownloadGrant, string) {
		t.Helper()
		token := digest("token-" + key)
		grant, err := store.IssueDownloadGrant(ctx, contractSite, pack, version, digest("request-"+key), token, time.Hour)
		check(err)
		return grant, token
	}
	first, firstToken := issue(main, guide.ID, "first")
	second, secondToken := issue(main, guideV2.ID, "second")
	_, err = store.AcceptDownloadTerms(ctx, contractSite, first.ID, firstToken, 1)
	check(err)
	_, err = store.AcceptDownloadTerms(ctx, contractSite, second.ID, secondToken, 1)
	check(err)
	transfer := func(grant DownloadGrant, token, method string, status int, bytes int64) {
		t.Helper()
		asset, err := store.AuthorizeDownload(ctx, contractSite, grant.ID, token, method, false)
		check(err)
		if method == "GET" && status != 0 {
			check(store.AdmitDownloadTransfer(ctx, contractSite, grant.ID, asset.AuditID, token, status))
		}
		if status != 0 {
			check(store.RecordDownloadResult(ctx, contractSite, asset.AuditID, status, bytes))
		}
	}
	transfer(first, firstToken, "GET", 200, 18000)
	transfer(second, secondToken, "GET", 206, 512)
	transfer(second, secondToken, "HEAD", 200, 0)
	transfer(second, secondToken, "GET", 0, 0)
	revokedGrant, _ := issue(expiringOpen(t, store, contractSite, calendar.ID), calendar.ID, "third")
	check(store.RevokeDownloadGrant(ctx, contractSite, revokedGrant.ID))
	// A password now would have required an unlock proof for the transfers above.
	verifier, err := password.NewVerifier("a synthetic package password")
	check(err)
	_, err = store.SetDownloadPackagePassword(ctx, contractSite, main, 0, verifier)
	check(err)

	// List: filters, literal search, order, paging and lifetime totals.
	list := func(q DownloadPackageQuery) []uuid.UUID {
		t.Helper()
		if q.Limit == 0 {
			q.Limit = 100
		}
		page, err := store.QueryDownloadPackages(ctx, contractSite, q)
		check(err)
		ids := make([]uuid.UUID, 0, len(page.Items))
		for _, item := range page.Items {
			ids = append(ids, item.PackageID)
		}
		return ids
	}
	if got := list(DownloadPackageQuery{Status: DownloadStatusRevoked}); !slices.Equal(got, []uuid.UUID{revoked}) {
		t.Fatalf("revoked view %v", got)
	}
	if got := list(DownloadPackageQuery{Status: DownloadStatusExpired}); !slices.Equal(got, []uuid.UUID{expiring}) {
		t.Fatalf("expired view %v", got)
	}
	if got := list(DownloadPackageQuery{Status: DownloadStatusActive}); slices.Contains(got, revoked) || slices.Contains(got, expiring) || !slices.Contains(got, main) {
		t.Fatalf("active view %v", got)
	}
	if got := list(DownloadPackageQuery{Search: "field GUIDE"}); !slices.Equal(got, []uuid.UUID{main}) {
		t.Fatalf("case-insensitive search %v", got)
	}
	if got := list(DownloadPackageQuery{Search: "100%"}); !slices.Equal(got, []uuid.UUID{main}) {
		t.Fatalf("literal percent search %v", got)
	}
	if got := list(DownloadPackageQuery{Search: "%"}); !slices.Equal(got, []uuid.UUID{main}) {
		t.Fatalf("a percent sign matched other labels: %v", got)
	}
	if got := list(DownloadPackageQuery{Search: "_"}); len(got) != 0 {
		t.Fatalf("an underscore matched as a wildcard: %v", got)
	}
	oldest, newest := list(DownloadPackageQuery{}), list(DownloadPackageQuery{Newest: true})
	reversed := slices.Clone(newest)
	slices.Reverse(reversed)
	if len(oldest) != 5 || !slices.Equal(oldest, reversed) || newest[len(newest)-1] != main {
		t.Fatalf("orders %v and %v", oldest, newest)
	}
	var paged []uuid.UUID
	for after := uuid.Nil; ; {
		page, err := store.QueryDownloadPackages(ctx, contractSite, DownloadPackageQuery{Newest: true, Limit: 2, After: after})
		check(err)
		for _, item := range page.Items {
			paged = append(paged, item.PackageID)
		}
		if page.Next == "" {
			break
		}
		after = uuid.MustParse(page.Next)
	}
	if !slices.Equal(paged, newest) {
		t.Fatalf("newest pages %v, want %v", paged, newest)
	}
	page, err := store.QueryDownloadPackages(ctx, contractSite, DownloadPackageQuery{Search: "field guide", Limit: 1})
	check(err)
	item := page.Items[0]
	if item.VersionCount != 2 || item.Transfers != 2 || !item.TermsRequired || !item.PasswordProtected || item.GrantsIssued != 2 ||
		item.CreatedAt == nil || time.Since(*item.CreatedAt) > time.Hour || item.ContentID != nil || item.DownloadLimit != 3 {
		t.Fatalf("summary %+v", item)
	}
	for _, invalid := range []DownloadPackageQuery{{Limit: 0}, {Limit: 101}, {Limit: 1, Status: "draft"}, {Limit: 1, Search: "bad\x00"}} {
		if _, err := store.QueryDownloadPackages(ctx, contractSite, invalid); !errors.Is(err, ErrInvalid) {
			t.Fatalf("invalid query %+v: %v", invalid, err)
		}
	}
	counts, err := store.CountDownloadPackages(ctx, contractSite, nil)
	check(err)
	if counts != (DownloadPackageCounts{All: 5, Active: 3, Expired: 1, Revoked: 1}) {
		t.Fatalf("counts %+v", counts)
	}

	// Detail: files newest first with their own grants and transfers.
	detail, err := store.DownloadPackage(ctx, contractSite, main)
	check(err)
	if len(detail.Versions) != 2 || detail.Versions[0].VersionID != guideV2.ID || detail.Versions[1].VersionID != guide.ID ||
		detail.Versions[0].Grants != 1 || detail.Versions[0].Transfers != 1 || detail.Versions[1].Transfers != 1 ||
		detail.Versions[0].Name != "field-guide-v2.pdf" || detail.Versions[0].FileID != guide.FileID || detail.Versions[0].Checksum != guideV2.Checksum ||
		detail.TermsVersion != 1 || detail.PasswordVersion != 1 || detail.Versions[0].UploadedAt.IsZero() {
		t.Fatalf("detail %+v", detail)
	}
	if _, err := store.DownloadPackage(ctx, foreignSite, main); !errors.Is(err, ErrNotFound) {
		t.Fatalf("foreign detail: %v", err)
	}

	// Grants: newest first, paged, with terms and limits but no account.
	grants, err := store.DownloadPackageGrants(ctx, contractSite, main, uuid.Nil, 1)
	check(err)
	if len(grants.Items) != 1 || grants.Items[0].GrantID != second.ID || grants.Next != second.ID.String() ||
		grants.Items[0].DownloadsUsed != 1 || grants.Items[0].DownloadLimit != 3 || grants.Items[0].TermsAccepted != 1 ||
		grants.Items[0].FileName != "field-guide-v2.pdf" || !grants.Items[0].Current || grants.Items[0].AccountBound || grants.Items[0].IssuedAt == nil {
		t.Fatalf("first grant page %+v", grants)
	}
	grants, err = store.DownloadPackageGrants(ctx, contractSite, main, second.ID, 1)
	check(err)
	if len(grants.Items) != 1 || grants.Items[0].GrantID != first.ID || grants.Next != "" {
		t.Fatalf("second grant page %+v", grants)
	}
	if _, err := store.DownloadPackageGrants(ctx, foreignSite, main, uuid.Nil, 10); !errors.Is(err, ErrNotFound) {
		t.Fatalf("foreign grants: %v", err)
	}

	// Log: the site's audit, newest first, filtered and paged without gaps.
	from, until := time.Now().Add(-time.Hour), time.Now().Add(time.Minute)
	all, err := store.DownloadLog(ctx, contractSite, DownloadLogQuery{From: from, Until: until, Limit: MaxDownloadLogPage})
	check(err)
	events := map[string]int{}
	for i, entry := range all.Items {
		events[entry.Event]++
		if i > 0 && entry.OccurredAt.After(all.Items[i-1].OccurredAt) {
			t.Fatal("log is not newest first")
		}
		if entry.Event != "package_revoked" && (entry.GrantID == nil || entry.VersionID == nil || entry.FileName == "") {
			t.Fatalf("grant entry without its file %+v", entry)
		}
	}
	if events["grant_issued"] != 3 || events["get"] != 3 || events["head"] != 1 || events["grant_revoked"] != 1 || events["package_revoked"] != 1 {
		t.Fatalf("log events %v", events)
	}
	var walked []DownloadLogEntry
	for cursor := (DownloadLogCursor{}); ; {
		page, err := store.DownloadLog(ctx, contractSite, DownloadLogQuery{From: from, Until: until, Limit: 2, Before: cursor})
		check(err)
		walked = append(walked, page.Items...)
		if page.Next == "" {
			break
		}
		cursor, err = ParseDownloadLogCursor(page.Next)
		check(err)
	}
	if len(walked) != len(all.Items) {
		t.Fatalf("paged log returned %d entries, want %d", len(walked), len(all.Items))
	}
	for i := range walked {
		if walked[i].auditID != all.Items[i].auditID {
			t.Fatal("paged log differs from one page")
		}
	}
	gets, err := store.DownloadLog(ctx, contractSite, DownloadLogQuery{PackageID: main, Event: "get", From: from, Until: until, Limit: 10})
	check(err)
	if len(gets.Items) != 3 {
		t.Fatalf("filtered log %+v", gets.Items)
	}
	var visited int
	check(store.VisitDownloadLog(ctx, contractSite, DownloadLogQuery{From: from, Until: until}, func(DownloadLogEntry) error { visited++; return nil }))
	if visited != len(all.Items) {
		t.Fatalf("export visited %d entries", visited)
	}
	foreignLog, err := store.DownloadLog(ctx, foreignSite, DownloadLogQuery{From: from, Until: until, Limit: 10})
	check(err)
	if len(foreignLog.Items) != 0 {
		t.Fatal("log leaked another site's audit")
	}
	for _, invalid := range []DownloadLogQuery{{From: from, Until: until}, {From: from, Until: from.Add(32 * 24 * time.Hour), Limit: 1},
		{From: from, Until: until, Limit: 1, Event: "delete"}, {From: from, Until: until, Limit: 1, Before: DownloadLogCursor{AuditID: uuid.New()}}} {
		if _, err := store.DownloadLog(ctx, contractSite, invalid); !errors.Is(err, ErrInvalid) {
			t.Fatalf("invalid log query %+v: %v", invalid, err)
		}
	}

	// Daily: a window starting yesterday noon has a partial first day.
	today := time.Now().UTC().Truncate(24 * time.Hour)
	daily, err := store.DownloadPackageDaily(ctx, contractSite, main, today.Add(-12*time.Hour), today.Add(24*time.Hour))
	check(err)
	if len(daily.Days) != 2 || daily.Days[0].Day != today.Add(-24*time.Hour).Format(time.DateOnly) || daily.Days[0].Transfers != 0 ||
		daily.Days[1].Day != today.Format(time.DateOnly) || daily.Days[1].Transfers != 2 || daily.Days[1].Bytes != 18512 {
		t.Fatalf("daily %+v", daily)
	}
	if _, err := store.DownloadPackageDaily(ctx, contractSite, uuid.New(), today, today.Add(time.Hour)); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown package daily: %v", err)
	}
	if _, err := store.DownloadPackageDaily(ctx, contractSite, main, today, today.Add(32*24*time.Hour)); !errors.Is(err, ErrInvalid) {
		t.Fatalf("long daily window: %v", err)
	}
}

// expiringOpen creates a short-lived open package whose grant the contract revokes.
func expiringOpen(t *testing.T, store *Store, site, version uuid.UUID) uuid.UUID {
	t.Helper()
	id, err := store.CreateDownloadPackage(t.Context(), DownloadPackageInput{SiteID: site, Label: "Workshop slides",
		Versions: []uuid.UUID{version}, ExpiresAt: time.Now().Add(2 * time.Hour)})
	if err != nil {
		t.Fatal(err)
	}
	return id
}
