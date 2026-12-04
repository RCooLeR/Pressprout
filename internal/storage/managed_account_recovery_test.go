package storage

import (
	"errors"
	"github.com/google/uuid"
	"strings"
	"testing"
)

func TestManagedAccountRecoveryFenceContract(t *testing.T) {
	ctx, s, _, _ := contractStore(t, false)
	site := uuid.New()
	owner := analyticsOperationSession(t, s, site, "account-recovery-admin", UserGrant{Role: "admin"}, true)
	var releases []OperationRelease
	for _, operation := range []string{"getManagedUser", "listAccountActivity", "listManagedUserGrantHistory"} {
		release, err := s.PrepareSiteOperation(ctx, OperationAuthority(owner), operation)
		if err != nil {
			t.Fatal(err)
		}
		releases = append(releases, release)
	}
	var err error
	_, err = s.db.ExecContext(ctx, s.bind("INSERT INTO "+s.restoreTable()+"(singleton,site_id,cache_epoch,runtime_digest,phase) VALUES(1,?,?,?,'ready')"), site.String(), uuid.NewString(), strings.Repeat("0", 64))
	if err != nil {
		t.Fatal(err)
	}
	for _, release := range releases {
		if err = s.FenceOperationRelease(ctx, release); !errors.Is(err, ErrRestoreMaintenance) {
			t.Fatal("recovery epoch released account audit", err)
		}
	}
}
