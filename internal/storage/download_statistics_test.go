package storage

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestValidDownloadStatisticsWindow(t *testing.T) {
	last := time.Date(9999, time.December, 31, 23, 59, 59, 999999000, time.UTC)
	if !ValidDownloadStatisticsWindow(last.Add(-MaxDownloadStatisticsWindow), last) {
		t.Fatal("the exact maximum window at the final stored microsecond must be accepted")
	}
	if ValidDownloadStatisticsWindow(last.Add(-time.Hour), last.Add(time.Nanosecond)) {
		t.Fatal("a bound rounding into year 10000 must be rejected")
	}
	if ValidDownloadStatisticsWindow(last, last) || ValidDownloadStatisticsWindow(last, last.Add(-time.Hour)) {
		t.Fatal("the requested window must be positive")
	}
}

func TestDownloadStatisticsContract(t *testing.T) {
	ctx, store, engine, dsn := contractStore(t, false)
	// Populate the predecessor and exercise an index-only upgrade with retained
	// audit, quota and revocation data. A fresh schema alone misses this path.
	migrateUpgradeFixture(t, ctx, engine, dsn, 144)
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	exec := func(query string, args ...any) {
		t.Helper()
		_, err := store.db.ExecContext(ctx, store.bind(query), args...)
		check(err)
	}
	foreignSite := uuid.New()
	create := func(site uuid.UUID, label string, expires time.Time) (uuid.UUID, uuid.UUID) {
		t.Helper()
		file, err := store.RegisterPrivateFileVersion(ctx, site, PrivateFileVersion{
			Name: "private.txt", Checksum: strings.Repeat("a", 64), Size: 4000000000, ContentType: "text/plain",
		})
		check(err)
		packageID := uuid.New()
		var expiry any
		if !expires.IsZero() {
			expiry = expires
		}
		exec(`INSERT INTO download_packages(site_id,package_id,label,expires_at,generation,grant_quota,grants_issued,revoked)
			VALUES (?,?,?,?,1,7,0,FALSE)`, store.id(site), store.id(packageID), label, expiry)
		exec("INSERT INTO download_package_files(site_id,package_id,version_id) VALUES (?,?,?)",
			store.id(site), store.id(packageID), store.id(file.ID))
		return packageID, file.ID
	}
	begin := time.Now().UTC().Truncate(time.Microsecond)
	expires := begin.Add(time.Hour)
	pkg, file := create(contractSite, "Existing package", expires)
	other, _ := create(contractSite, "Empty package", time.Time{})
	foreign, _ := create(foreignSite, "Foreign package", time.Time{})
	grant := uuid.New()
	// The current grant APIs need the later terms tables. Seed the retained
	// grant, quota and audit rows using their v144 columns.
	exec(`INSERT INTO download_grants(site_id,grant_id,package_id,version_id,generation,request_digest,token_digest,expires_at,revoked)
		VALUES (?,?,?,?,1,?,?,?,TRUE)`, store.id(contractSite), store.id(grant), store.id(pkg), store.id(file),
		strings.Repeat("b", 64), strings.Repeat("c", 64), begin.Add(time.Minute))
	exec("UPDATE download_packages SET grants_issued=1,revoked=TRUE,generation=2 WHERE site_id=? AND package_id=?",
		store.id(contractSite), store.id(pkg))
	audit := func(offset time.Duration, event string, ranged bool, status int, bytes int64) {
		t.Helper()
		grantID := store.nullableID(grant)
		if event == "package_revoked" {
			grantID = nil
		}
		var statusCode, bytesWritten any
		if status != 0 {
			statusCode, bytesWritten = status, bytes
		}
		exec(`INSERT INTO download_audit(site_id,audit_id,package_id,grant_id,event_name,range_requested,status_code,bytes_written,occurred_at)
			VALUES (?,?,?,?,?,?,?,?,?)`, store.id(contractSite), store.id(uuid.New()), store.id(pkg), grantID,
			event, ranged, statusCode, bytesWritten, begin.Add(offset))
	}
	audit(0, "grant_issued", false, 0, 0)
	audit(-time.Microsecond, "get", false, 200, 99)
	audit(time.Microsecond, "get", false, 200, 3500000000)
	audit(2*time.Microsecond, "get", true, 206, 2000000000)
	audit(3*time.Microsecond, "head", true, 304, 0)
	audit(4*time.Microsecond, "get", true, 416, 7)
	audit(5*time.Microsecond, "get", false, 0, 0)
	audit(6*time.Microsecond, "head", false, 200, 0)
	end := begin.Add(7 * time.Microsecond)
	audit(7*time.Microsecond, "get", false, 200, 99)
	audit(time.Microsecond, "grant_revoked", false, 0, 0)
	audit(time.Microsecond, "package_revoked", false, 0, 0)
	check(Migrate(ctx, engine, dsn))
	check(store.CheckSchema(ctx))
	var grantRevoked bool
	check(store.db.QueryRowContext(ctx, store.bind("SELECT revoked FROM download_grants WHERE site_id=? AND grant_id=?"),
		store.id(contractSite), store.id(grant)).Scan(&grantRevoked))
	if !grantRevoked {
		t.Fatal("migration lost the retained grant revocation")
	}

	first, err := store.ListDownloadPackages(ctx, contractSite, uuid.Nil, 1)
	check(err)
	if len(first.Items) != 1 || first.Next != first.Items[0].PackageID.String() {
		t.Fatalf("first page: %+v", first)
	}
	last, err := store.ListDownloadPackages(ctx, contractSite, first.Items[0].PackageID, 1)
	check(err)
	if len(last.Items) != 1 || last.Next != "" {
		t.Fatalf("last page: %+v", last)
	}
	items := map[uuid.UUID]DownloadPackageSummary{first.Items[0].PackageID: first.Items[0], last.Items[0].PackageID: last.Items[0]}
	retained := items[pkg]
	if retained.Label != "Existing package" || retained.GrantQuota != 7 || retained.GrantsIssued != 1 || !retained.Revoked || retained.ExpiresAt == nil || !retained.ExpiresAt.Equal(expires) || items[other].ExpiresAt != nil || items[other].Label != "Empty package" {
		t.Fatalf("listing leaked or lost package data: %+v", items)
	}
	noPackages, err := store.ListDownloadPackages(ctx, uuid.New(), uuid.Nil, 1)
	check(err)
	if noPackages.Items == nil || len(noPackages.Items) != 0 || noPackages.Next != "" {
		t.Fatalf("empty page: %+v", noPackages)
	}
	if _, err = store.ListDownloadPackages(ctx, contractSite, uuid.Nil, 101); !errors.Is(err, ErrInvalid) {
		t.Fatalf("invalid page size: %v", err)
	}

	got, err := store.DownloadPackageStatistics(ctx, contractSite, pkg, begin, end)
	check(err)
	want := DownloadStatistics{PackageID: pkg, From: begin, Until: end, GrantsIssued: 1, GetRequests: 4,
		HeadRequests: 2, RangeRequests: 3, FullResponses: 1, PartialResponses: 1, NotModified: 1,
		FailedResponses: 1, UnfinishedRequests: 1, BytesWritten: 5500000007}
	if got != want {
		t.Fatalf("statistics: got %+v, want %+v", got, want)
	}
	fractionalBegin, fractionalEnd := begin.Add(time.Nanosecond), end.Add(time.Nanosecond)
	got, err = store.DownloadPackageStatistics(ctx, contractSite, pkg, fractionalBegin, fractionalEnd)
	check(err)
	want.From, want.Until, want.GrantsIssued = fractionalBegin, fractionalEnd, 0
	want.GetRequests++
	want.FullResponses++
	want.BytesWritten += 99
	if got != want {
		t.Fatalf("fractional statistics: got %+v, want %+v", got, want)
	}
	got, err = store.DownloadPackageStatistics(ctx, contractSite, other, begin, end)
	check(err)
	if got != (DownloadStatistics{PackageID: other, From: begin, Until: end}) {
		t.Fatalf("empty package included another package's events: %+v", got)
	}
	if _, err = store.DownloadPackageStatistics(ctx, contractSite, foreign, begin, end); !errors.Is(err, ErrNotFound) {
		t.Fatalf("foreign package statistics: %v", err)
	}
	if _, err = store.DownloadPackageStatistics(ctx, contractSite, pkg, begin, begin.Add(MaxDownloadStatisticsWindow+time.Nanosecond)); !errors.Is(err, ErrInvalid) {
		t.Fatalf("oversized statistics window: %v", err)
	}
	// Dropping the index must also be safe on InnoDB, where an added index can
	// otherwise take over foreign-key enforcement from an implicit index.
	migrateUpgradeFixture(t, ctx, engine, dsn, 144)
	check(Migrate(ctx, engine, dsn))
}
