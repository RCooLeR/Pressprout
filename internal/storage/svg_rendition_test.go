package storage

import (
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/content"
)

// An SVG original has only a sanitized SVG rendition and a raster only a JPEG
// one; every read returns the format, social images stay raster, and a
// downgrade is refused while SVG renditions remain.
func TestSVGRenditionContract(t *testing.T) {
	ctx, s, engine, _ := contractStore(t, false)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	site := uuid.New()
	drawing := registerEditorialTestMedia(t, ctx, s, site, uuid.Nil, "diagram.svg", content.SVGRendition)
	photo := registerEditorialTestMedia(t, ctx, s, site, uuid.Nil, "photo.png", "image/png")
	svg := FeaturedRendition{Checksum: strings.Repeat("c", 64), Size: 321, Width: 1080, Height: 384, MediaType: content.SVGRendition}
	jpeg := FeaturedRendition{Checksum: strings.Repeat("d", 64), Size: 123, Width: 640, Height: 480, MediaType: content.JPEGRendition}
	png := jpeg
	png.MediaType = "image/png"
	for name, set := range map[string]func(*FeaturedRendition) error{
		"featured": func(r *FeaturedRendition) error { return s.SetFeaturedRendition(ctx, site, drawing.ID, r) },
		"inline":   func(r *FeaturedRendition) error { return s.SetInlineRendition(ctx, site, drawing.ID, r) },
	} {
		for _, wrong := range []FeaturedRendition{jpeg, png, {Checksum: jpeg.Checksum, Size: 1, Width: 1, Height: 1}} {
			if err := set(&wrong); !errors.Is(err, ErrInvalid) {
				t.Fatalf("%s: SVG original accepted a %q rendition: %v", name, wrong.MediaType, err)
			}
		}
		must(set(&svg))
	}
	if err := s.SetFeaturedRendition(ctx, site, photo.ID, &svg); !errors.Is(err, ErrInvalid) {
		t.Fatalf("raster original accepted an SVG rendition: %v", err)
	}
	webp := FeaturedRendition{Checksum: strings.Repeat("e", 64), Size: 234, Width: 2560, Height: 1280, MediaType: content.WebPRendition}
	if err := s.SetFeaturedRendition(ctx, site, drawing.ID, &webp); !errors.Is(err, ErrInvalid) {
		t.Fatalf("SVG original accepted a WebP rendition: %v", err)
	}
	webpSite := uuid.New()
	logo := registerEditorialTestMedia(t, ctx, s, webpSite, uuid.Nil, "logo.png", "image/png")
	must(s.SetFeaturedRendition(ctx, webpSite, logo.ID, &webp))
	if _, err := s.SetSiteSEOSettings(ctx, webpSite, 0, content.SiteSEO{OrganizationName: "Example", OrganizationURL: "https://example.test", OrganizationLogo: logo.ID.String()}); err != nil {
		t.Fatalf("site SEO rejected WebP raster logo: %v", err)
	}
	if got, err := s.SiteSEOImageRendition(ctx, webpSite, logo.ID); err != nil || got != webp {
		t.Fatalf("WebP site SEO image: %+v %v", got, err)
	}
	must(s.SetFeaturedRendition(ctx, webpSite, logo.ID, nil))
	// The zero value is a JPEG, as every rendition was before SVG.
	must(s.SetFeaturedRendition(ctx, site, photo.ID, &FeaturedRendition{Checksum: jpeg.Checksum, Size: jpeg.Size, Width: jpeg.Width, Height: jpeg.Height}))

	must(s.SetMediaEditorial(ctx, site, drawing.ID, true))
	if got, err := s.MediaPickerThumbnail(ctx, site, drawing.ID, false); err != nil || got != svg {
		t.Fatalf("SVG picker thumbnail: %+v %v", got, err)
	}
	if got, err := s.MediaPickerThumbnail(ctx, site, photo.ID, true); err != nil || got != jpeg {
		t.Fatalf("JPEG picker thumbnail: %+v %v", got, err)
	}
	featured, err := s.FeaturedVerificationPage(ctx, site, uuid.Nil)
	must(err)
	if len(featured) != 2 {
		t.Fatalf("verification lists %d featured renditions, want both formats", len(featured))
	}

	// Social cards and logos need pixels: an SVG cover rendition is not one.
	for _, settings := range []content.SiteSEO{{SocialImage: drawing.ID.String()}, {OrganizationName: "Example", OrganizationURL: "https://example.test", OrganizationLogo: drawing.ID.String()}} {
		if _, err := s.SetSiteSEOSettings(ctx, site, 0, settings); !errors.Is(err, ErrSiteSEOImageUnavailable) {
			t.Fatalf("site SEO accepted an SVG image: %v", err)
		}
	}
	_, err = s.SetSiteSEOSettings(ctx, site, 0, content.SiteSEO{SocialImage: photo.ID.String()})
	must(err)
	if got, err := s.SiteSEOImageRendition(ctx, site, photo.ID); err != nil || got != jpeg {
		t.Fatalf("raster social image: %+v %v", got, err)
	}
	if _, err := s.SiteSEOImageRendition(ctx, site, drawing.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("SVG served as a site SEO image: %v", err)
	}

	// Older binaries would serve an SVG rendition as a JPEG.
	source, err := newCoreMigrationSource(engine)
	must(err)
	defer source.Close()
	run := func(version uint, read func(uint) (io.ReadCloser, string, error)) error {
		t.Helper()
		body, _, err := read(version)
		must(err)
		defer body.Close()
		statement, err := io.ReadAll(body)
		must(err)
		if engine != PostgreSQL && strings.HasPrefix(string(statement), "-- require") {
			return (mysqlMigrationDriver{db: s.db, ctx: ctx}).Run(strings.NewReader(string(statement)))
		}
		_, err = s.db.ExecContext(ctx, string(statement))
		return err
	}
	if err := run(363, source.ReadDown); err == nil || !strings.Contains(err.Error(), "withdraw SVG inline renditions") {
		t.Fatalf("inline media type dropped while an SVG rendition remains: %v", err)
	}
	must(s.SetInlineRendition(ctx, site, drawing.ID, nil))
	must(run(363, source.ReadDown))
	if err := run(362, source.ReadDown); err == nil || !strings.Contains(err.Error(), "withdraw SVG cover renditions") {
		t.Fatalf("cover media type dropped while an SVG rendition remains: %v", err)
	}
	must(s.SetFeaturedRendition(ctx, site, drawing.ID, nil))
	must(run(362, source.ReadDown))
	var kept int
	must(s.db.QueryRowContext(ctx, s.bind("SELECT COUNT(*) FROM public_featured_media WHERE site_id=?"), s.id(site)).Scan(&kept))
	if kept != 1 {
		t.Fatalf("downgrade kept %d JPEG renditions, want 1", kept)
	}
	must(run(362, source.ReadUp))
	must(run(363, source.ReadUp))
	if got, err := s.MediaPickerThumbnail(ctx, site, photo.ID, true); err != nil || got.MediaType != content.JPEGRendition {
		t.Fatalf("upgrade did not default existing renditions to JPEG: %+v %v", got, err)
	}
	must(s.SetFeaturedRendition(ctx, site, drawing.ID, &svg))
}
