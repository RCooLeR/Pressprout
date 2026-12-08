package importer

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/content"
)

const wpStickyOne = "<wp:is_sticky>1</wp:is_sticky>"
const wpStickyZero = "<wp:is_sticky>0</wp:is_sticky>"

func TestWordPressStickyPostImport(t *testing.T) {
	wxr, acf, mapping := fixture(t)
	target := newFakeTarget(mapping)
	target.postType = mapping.Types["post"].TypeID
	opts := Options{SiteID: uuid.New(), ActorID: uuid.New(), HostID: uuid.New(), Publish: true}
	apply := func(raw string) (Report, error) {
		t.Helper()
		return Apply(t.Context(), target, strings.NewReader(raw), bytes.NewReader(acf), mapping, opts)
	}
	withPostFlag := func(flag string) string {
		const title = "<title>Library opening</title>"
		return strings.Replace(string(wxr), title, title+flag, 1)
	}
	// Before sticky support, the same WXR with a sticky value yielded this
	// exact checkpoint, including the already published article.
	if report, err := apply(string(wxr)); err != nil || report.Outcomes["created"] != 3 || report.Published != 1 {
		t.Fatalf("seed imports: %v (%v)", report.Outcomes, err)
	}
	legacy := target.items[100]
	if report, err := apply(withPostFlag(wpStickyZero)); err != nil || report.Outcomes["unchanged"] != 3 ||
		target.items[100].Fingerprint != legacy.Fingerprint || !bytes.Equal(target.items[100].Draft.Body, legacy.Draft.Body) {
		t.Fatalf("an explicit WordPress 0 changed a legacy checkpoint: %v (%v)", report.Outcomes, err)
	}
	opts.Publish = false
	source := strings.Replace(withPostFlag(wpStickyOne+wpStickyOne), "<title>Відкриття бібліотеки</title>",
		"<title>Відкриття бібліотеки</title>"+wpStickyOne, 1)
	report, err := apply(source)
	if err != nil || report.Outcomes["updated"] != 1 || report.Published != 0 || target.items[100].PublishPath != "" {
		t.Fatalf("one imported post should become sticky in the draft: %v (%v)", report.Outcomes, err)
	}
	post := target.items[100]
	draft, err := content.ArticleSticky(post.Draft.Body)
	if err != nil || !draft || post.Fingerprint == legacy.Fingerprint {
		t.Fatal("imported post lost its sticky flag or failed to update the checkpoint")
	}
	var imported struct {
		Blocks []struct {
			Type  string     `json:"type"`
			Attrs sourceItem `json:"attrs"`
		} `json:"blocks"`
	}
	if err := json.Unmarshal(post.Draft.Body, &imported); err != nil || len(imported.Blocks) == 0 {
		t.Fatal("missing retained WordPress source")
	}
	original := imported.Blocks[len(imported.Blocks)-1]
	if original.Type != "wordpress.source" || !original.Attrs.Sticky {
		t.Fatal("the retained WordPress source lost the imported sticky marker")
	}
	if sticky, err := content.ArticleSticky(target.items[101].Draft.Body); sticky || err != nil {
		t.Fatal("a source page became sticky")
	}
	if report, err = apply(source); err != nil || report.Outcomes["unchanged"] != 3 {
		t.Fatalf("repeat sticky import should be unchanged: %v (%v)", report.Outcomes, err)
	}
	target.edited = 100
	if report, err = apply(withPostFlag(wpStickyZero)); !errors.Is(err, ErrUnreconciled) || report.Outcomes["conflict"] != 1 ||
		target.items[100].Fingerprint != post.Fingerprint {
		t.Fatalf("import must preserve an editorial conflict: %v (%v)", report.Outcomes, err)
	}
	target.edited = 0
	if report, err = apply(withPostFlag(wpStickyZero)); err != nil || report.Outcomes["updated"] != 1 ||
		target.items[100].Fingerprint != legacy.Fingerprint {
		t.Fatalf("unsetting sticky should restore the canonical unstuck body: %v (%v)", report.Outcomes, err)
	}
	opts.Publish = true
	protected := withPostFlag(wpStickyOne + "<wp:post_password>fixture-password</wp:post_password>")
	if report, err = apply(protected); err != nil || report.Published != 0 || target.items[100].PublishPath != "" ||
		bytes.Contains(target.items[100].Draft.Body, []byte("fixture-password")) ||
		!bytes.Contains(target.items[100].Draft.Body, []byte(`"password_protected":true`)) {
		t.Fatalf("a source-protected sticky post must remain draft-only: %v (%v)", report.Outcomes, err)
	}
}

func TestWordPressStickyPostToCustomType(t *testing.T) {
	wxr, acf, mapping := fixture(t)
	target := newFakeTarget(mapping)
	source := strings.Replace(string(wxr), "<title>Library opening</title>", "<title>Library opening</title>"+wpStickyOne, 1)
	opts := Options{SiteID: uuid.New(), ActorID: uuid.New(), HostID: uuid.New(), Publish: true}
	for _, outcome := range []string{"created", "unchanged"} {
		report, err := Apply(t.Context(), target, strings.NewReader(source), bytes.NewReader(acf), mapping, opts)
		if err != nil || report.Outcomes[outcome] != 3 || report.Inventory.Unsupported["wordpress_sticky_source_retained"] != 1 {
			t.Fatalf("custom type import: %v, %v (%v)", report.Outcomes, report.Inventory.Unsupported, err)
		}
		body := target.items[100].Draft.Body
		if sticky, err := content.ArticleSticky(body); sticky || err != nil || !bytes.Contains(body, []byte(`"is_sticky":true`)) {
			t.Fatalf("expected sticky source without native sticky: %v (%v)", sticky, err)
		}
	}
}

func TestWordPressStickyPostRejectsInvalidSingleton(t *testing.T) {
	wxr, acf, mapping := fixture(t)
	for name, flag := range map[string]string{
		"empty":        "<wp:is_sticky/>",
		"truthy":       "<wp:is_sticky>true</wp:is_sticky>",
		"nested":       "<wp:is_sticky><value>1</value></wp:is_sticky>",
		"conflict":     wpStickyOne + wpStickyZero,
		"empty repeat": wpStickyOne + "<wp:is_sticky/>",
	} {
		t.Run(name, func(t *testing.T) {
			target := newFakeTarget(mapping)
			const title = "<title>Library opening</title>"
			source := strings.Replace(string(wxr), title, title+flag, 1)
			report, err := Apply(t.Context(), target, strings.NewReader(source), bytes.NewReader(acf), mapping,
				Options{SiteID: uuid.New(), ActorID: uuid.New()})
			if !errors.Is(err, ErrUnreconciled) || report.Outcomes["rejected"] != 1 || target.items[100].ExternalID != 0 {
				t.Fatalf("invalid sticky value should reject only its proposed item: %v (%v)", report.Outcomes, err)
			}
		})
	}
}
