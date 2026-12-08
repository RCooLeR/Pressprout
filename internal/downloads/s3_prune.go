package downloads

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/xml"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/storage"
)

// maxMirrorListBytes bounds one ListObjectsV2 page (1,000 keys by default).
const maxMirrorListBytes = 8 << 20

// mirrorObject is one blob copy in the private mirror: the mirror keeps
// one object per site and checksum under the configured prefix.
type mirrorObject struct {
	Site         uuid.UUID
	Checksum     string
	Size         int64
	LastModified time.Time
}

// listObjects returns one page of the mirror's blob objects and the token
// for the next page. Keys that are not "<prefix>/<site>/<checksum>" are
// skipped, so other objects in the bucket are never candidates.
func (m *S3Mirror) listObjects(ctx context.Context, token string) ([]mirrorObject, string, error) {
	prefix := ""
	if m.prefix != "" {
		prefix = m.prefix + "/"
	}
	listing := m.endpoint.JoinPath(m.bucket)
	query := listing.Query()
	query.Set("list-type", "2")
	if prefix != "" {
		query.Set("prefix", prefix)
	}
	if token != "" {
		query.Set("continuation-token", token)
	}
	listing.RawQuery = query.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, listing.String(), nil)
	if err != nil {
		return nil, "", errMirrorUnavailable
	}
	response, err := m.send(ctx, req, emptyPayloadHash)
	if err != nil {
		return nil, "", err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK || response.Header.Get("Content-Encoding") != "" {
		return nil, "", errMirrorUnavailable
	}
	raw, err := io.ReadAll(io.LimitReader(response.Body, maxMirrorListBytes+1))
	if err != nil || len(raw) > maxMirrorListBytes {
		return nil, "", errMirrorUnavailable
	}
	var page struct {
		IsTruncated           bool   `xml:"IsTruncated"`
		NextContinuationToken string `xml:"NextContinuationToken"`
		Contents              []struct {
			Key          string `xml:"Key"`
			Size         int64  `xml:"Size"`
			LastModified string `xml:"LastModified"`
		} `xml:"Contents"`
	}
	if err := xml.Unmarshal(raw, &page); err != nil {
		return nil, "", errMirrorUnavailable
	}
	objects := make([]mirrorObject, 0, len(page.Contents))
	for _, item := range page.Contents {
		rest, ok := strings.CutPrefix(item.Key, prefix)
		siteText, checksum, found := strings.Cut(rest, "/")
		site, siteErr := uuid.Parse(siteText)
		modified, timeErr := time.Parse(time.RFC3339Nano, item.LastModified)
		if !ok || !found || siteErr != nil || site == uuid.Nil || site.String() != siteText || !blobName(checksum) ||
			timeErr != nil || item.Size < 1 {
			continue
		}
		objects = append(objects, mirrorObject{Site: site, Checksum: checksum, Size: item.Size, LastModified: modified.UTC()})
	}
	next := ""
	if page.IsTruncated {
		if page.NextContinuationToken == "" {
			return nil, "", errMirrorUnavailable
		}
		next = page.NextContinuationToken
	}
	return objects, next, nil
}

// deleteObject removes one site's copy of a blob. A copy that is already
// gone counts as deleted.
func (m *S3Mirror) deleteObject(ctx context.Context, site uuid.UUID, checksum string) error {
	if site == uuid.Nil || !blobName(checksum) {
		return storage.ErrInvalid
	}
	object := m.endpoint.JoinPath(m.bucket, m.prefix, site.String(), checksum)
	req, err := http.NewRequestWithContext(ctx, http.MethodDelete, object.String(), nil)
	if err != nil {
		return errMirrorUnavailable
	}
	response, err := m.send(ctx, req, emptyPayloadHash)
	if err != nil {
		return err
	}
	response.Body.Close()
	switch response.StatusCode {
	case http.StatusOK, http.StatusNoContent, http.StatusNotFound:
		return nil
	default:
		return errMirrorUnavailable
	}
}

// blobName reports whether a name is a content address: a lowercase
// hexadecimal SHA-256 digest.
func blobName(name string) bool {
	raw, err := hex.DecodeString(name)
	return err == nil && len(raw) == sha256.Size && hex.EncodeToString(raw) == name
}
