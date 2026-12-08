package app

import (
	"context"
	"database/sql"
	"os"
	"strconv"
	"testing"

	"github.com/RCooLeR/Pressprout/pkg/extension"
)

// The storage scale fixture provides one localized identity per synthetic
// legacy projection. Public selections and withdrawal markers both need to
// survive movement from host storage to the package-owned table.
func seedLegacyScaleProjections(t *testing.T, ctx context.Context, db *sql.DB) int64 {
	t.Helper()
	expected, err := strconv.ParseInt(os.Getenv("PRESSPROUT_SCALE_ITEMS"), 10, 64)
	if err != nil || expected <= 0 {
		t.Fatal("expected a populated storage scale fixture")
	}
	result, err := db.ExecContext(ctx, `INSERT INTO module_projections
		(site_id,consumer,content_id,projection_version,publication_generation,revision,projection_data)
		SELECT c.site_id,'library.resource-tools.project',c.content_id,1,GREATEST(c.publication_generation,1),
			COALESCE(p.revision,0),CASE WHEN p.revision IS NULL THEN '{}' ELSE '{"words":25,"minutes":1}' END
		FROM content_items c JOIN content_types t ON t.type_id=c.type_id AND t.site_id=c.site_id
		LEFT JOIN published_items p ON p.content_id=c.content_id
		WHERE t.namespace='scale' OR (t.namespace='core' AND t.api_key IN ('page','post') AND
			EXISTS (SELECT 1 FROM content_types fixture WHERE fixture.site_id=t.site_id AND fixture.namespace='scale'))`)
	if err != nil {
		t.Fatal(err)
	}
	count, err := result.RowsAffected()
	if err != nil || count != expected {
		t.Fatalf("seeded %d legacy projection rows, expected %d: %v", count, expected, err)
	}
	return count
}

func verifyScaleModuleCopy(t *testing.T, ctx context.Context, db *sql.DB, expected int64) {
	t.Helper()
	owned := extension.ModuleStoragePrefix("library.resource-tools") + "projections"
	var rows int64
	if err := db.QueryRowContext(ctx, "SELECT COUNT(*) FROM "+owned).Scan(&rows); err != nil || rows != expected {
		t.Fatalf("module-owned table has %d rows, expected %d: %v", rows, expected, err)
	}
	query := `SELECT EXISTS(SELECT 1 FROM module_projections old_value
		LEFT JOIN ` + owned + ` new_value ON new_value.site_id=old_value.site_id AND new_value.consumer=old_value.consumer
		AND new_value.content_id=old_value.content_id AND new_value.projection_version=old_value.projection_version
		WHERE old_value.consumer='library.resource-tools.project' AND (new_value.content_id IS NULL
		OR old_value.revision<>new_value.revision OR old_value.publication_generation<>new_value.publication_generation
		OR old_value.projection_data<>new_value.projection_data))`
	var mismatch bool
	if err := db.QueryRowContext(ctx, query).Scan(&mismatch); err != nil || mismatch {
		t.Fatalf("module-owned projection identity or payload differs from its source: %v", err)
	}
}
