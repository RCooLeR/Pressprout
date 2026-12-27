package seo

import (
	"context"
	"encoding/xml"
	"errors"
	"net/http"
	"strings"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/address"
	"github.com/RCooLeR/Pressprout/internal/content"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

const (
	imageIndexPath   = "/sitemap-images.xml"
	imageShardPrefix = "/sitemap-images-"
	imageXMLNS       = "http://www.google.com/schemas/sitemap-image/1.1"
	// Leave room below the protocol limit of 50 MiB uncompressed.
	maxImageXMLBytes = 48 << 20
)

// ImageSitemapReader returns public pages and their approved rendition paths.
type ImageSitemapReader interface {
	ImageSitemapAnchors(context.Context, uuid.UUID, uuid.UUID) ([]uuid.UUID, error)
	ImageSitemapEntries(context.Context, uuid.UUID, uuid.UUID, uuid.UUID, uuid.UUID) ([]storage.ImageSitemapEntry, error)
}

type imageSitemapURL struct {
	XMLName  xml.Name               `xml:"url"`
	Location string                 `xml:"loc"`
	Images   []imageSitemapLocation `xml:"image:image"`
}

type imageSitemapLocation struct {
	Location string `xml:"image:loc"`
}

func (d Discovery) imageIndex(ctx context.Context, w http.ResponseWriter, r *http.Request) {
	entries, err := d.collectShardEntries(ctx, imageShardPrefix, func(hostID uuid.UUID) ([]uuid.UUID, error) {
		return d.ImageReader.ImageSitemapAnchors(ctx, d.SiteID, hostID)
	})
	if err != nil {
		sitemapUnavailable(w, r)
		return
	}
	if len(entries) == 0 {
		d.writeImageSitemap(ctx, w, r, nil)
		return
	}
	writeXML(w, r, sitemapIndex{XMLNS: xmlns, Entries: entries})
}

func (d Discovery) imageShard(ctx context.Context, w http.ResponseWriter, r *http.Request, start, end uuid.UUID) {
	rows, err := d.ImageReader.ImageSitemapEntries(ctx, d.SiteID, d.HostID, start, end)
	if err != nil || len(rows) > storage.MaxImageSitemapRows {
		sitemapUnavailable(w, r)
		return
	}
	d.writeImageSitemap(ctx, w, r, rows)
}

func (d Discovery) writeImageSitemap(ctx context.Context, w http.ResponseWriter, r *http.Request, rows []storage.ImageSitemapEntry) {
	body, err := d.encodeImageSitemap(ctx, rows)
	if err != nil {
		sitemapUnavailable(w, r)
		return
	}
	writeDiscovery(w, r, "application/xml; charset=utf-8", body)
}

func (d Discovery) encodeImageSitemap(ctx context.Context, rows []storage.ImageSitemapEntry) ([]byte, error) {
	body := imageXMLBuffer(xml.Header)
	encoder := xml.NewEncoder(&body)
	root := xml.StartElement{
		Name: xml.Name{Local: "urlset"},
		Attr: []xml.Attr{
			{Name: xml.Name{Local: "xmlns"}, Value: xmlns},
			{Name: xml.Name{Local: "xmlns:image"}, Value: imageXMLNS},
		},
	}
	if err := encoder.EncodeToken(root); err != nil {
		return nil, err
	}
	var policy address.Policy
	var policyLoaded bool
	for _, row := range rows {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		pageLink, ok, err := d.pageURL(ctx, &policy, &policyLoaded, row.Path)
		if err != nil {
			return nil, err
		}
		page := ""
		if ok && len(pageLink.String()) <= maxURLLength {
			page = pageLink.String()
		}
		if page == "" {
			continue
		}
		images := make([]imageSitemapLocation, 0, min(len(row.Images), storage.MaxImageSitemapImages))
		seen := make(map[string]struct{}, cap(images))
		for _, path := range row.Images {
			if !strings.HasPrefix(path, content.FeaturedImagePrefix) &&
				!strings.HasPrefix(path, content.InlineImagePrefix) &&
				!strings.HasPrefix(path, content.GalleryImagePrefix) {
				continue
			}
			loc := d.imageSitemapLocation(path)
			if _, duplicate := seen[loc]; loc == "" || duplicate {
				continue
			}
			seen[loc] = struct{}{}
			images = append(images, imageSitemapLocation{Location: loc})
			if len(images) == storage.MaxImageSitemapImages {
				break
			}
		}
		if len(images) > 0 {
			if err := encoder.Encode(imageSitemapURL{Location: page, Images: images}); err != nil {
				return nil, err
			}
		}
	}
	if err := encoder.EncodeToken(root.End()); err != nil {
		return nil, err
	}
	if err := encoder.Close(); err != nil {
		return nil, err
	}
	return body, nil
}

func (d Discovery) imageSitemapLocation(path string) string {
	if len(path) > maxURLLength {
		return ""
	}
	link, ok := AbsoluteURL(d.Origin, path)
	if !ok {
		return ""
	}
	loc := link.String()
	if len(loc) > maxURLLength {
		return ""
	}
	return loc
}

// Hold the whole document until encoding succeeds, including the closing tag.
// Limit buffer capacity as well as output length.
type imageXMLBuffer []byte

func (b *imageXMLBuffer) Write(p []byte) (int, error) {
	next := len(*b) + len(p)
	if next > maxImageXMLBytes {
		return 0, errors.New("image sitemap exceeds the XML size limit")
	}
	if next > cap(*b) {
		grown := make(imageXMLBuffer, len(*b), min(max(next, 2*cap(*b)), maxImageXMLBytes))
		copy(grown, *b)
		*b = grown
	}
	*b = append(*b, p...)
	return len(p), nil
}
