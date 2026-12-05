package storage

import (
	"context"
	"testing"

	"github.com/google/uuid"
)

// contentWriterRole defines custom:writer on a site: a role that edits content
// but holds no media or other site-wide capability.
func contentWriterRole(t *testing.T, ctx context.Context, store *Store, site uuid.UUID) string {
	t.Helper()
	const role = "custom:writer"
	if _, err := store.SetSiteRole(ctx, site, role, "Writer", []string{"content"}, 0); err != nil {
		t.Fatal(err)
	}
	return role
}
