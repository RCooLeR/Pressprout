package storage

import (
	"testing"

	"github.com/google/uuid"
)

// A background image in the design settings is claimed like an image block,
// so the revision checks, approves and delivers it the same way, and the
// media library lists the occurrence under the design entry.
func TestRevisionBodyClaimsBackgroundImages(t *testing.T) {
	inline := uuid.MustParse("019ac000-0000-7000-8000-000000000078")
	background := uuid.MustParse("019ac000-0000-7000-8000-000000000079")
	row := "019ac000-0000-7000-8000-000000000077"
	body, err := prepareRevisionBody([]byte(`{"format":"pressprout.blocks","version":1,"blocks":[
		{"id":"019ac000-0000-7000-8000-000000000051","type":"core.image","version":1,"attrs":{"version_id":"` + inline.String() + `","alt":"Hall","caption":""}}],
		"design":{"` + row + `":{"background":{"image":{"version_id":"` + background.String() + `","overlay":"ink","opacity":40}}}}}`))
	if err != nil {
		t.Fatal(err)
	}
	if len(body.images) != 2 || !body.images[inline] || !body.images[background] {
		t.Fatalf("claims: %v", body.images)
	}
	uses := (&Store{}).referenceOccurrences(&Snapshot{Body: body.json}, nil, body.images)
	found := false
	for _, use := range uses {
		if use.path == "design/"+row && use.target == background && use.kind == "media" {
			found = true
		}
	}
	if !found {
		t.Fatalf("occurrences: %+v", uses)
	}
}
