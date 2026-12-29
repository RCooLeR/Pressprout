package httpserver

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/RCooLeR/Pressprout/internal/content"
	"github.com/RCooLeR/Pressprout/internal/seo"
	"github.com/RCooLeR/Pressprout/internal/storage"
	"github.com/RCooLeR/Pressprout/pkg/host/metadata"
)

// Only copy public values into the hook. In particular the revision body,
// mutable settings and request credentials are not part of the contract.
func (h *publicHandler) pageMetadata(ctx context.Context, item storage.PublishedItem, namespace, key, canonical, schema string, resolved content.SEO) (metadata.Overrides, error) {
	if h.metadata.Page == nil {
		return metadata.Overrides{}, nil
	}
	page := metadata.Page{
		Identity: metadata.Identity{
			SiteID: h.siteID, HostID: h.hostID, ContentID: item.ContentID, TypeID: item.TypeID,
			TypeNamespace: namespace, TypeKey: key, Locale: item.Locale, Path: item.Path, CanonicalURL: canonical,
			Revision: item.Revision, PublishedAt: item.PublishedAt, UpdatedAt: item.UpdatedAt, RenderedAt: time.Now().UTC(),
		},
		Title: item.Title,
		Resolved: metadata.Resolved{
			Title: resolved.Title, Description: resolved.Description, Robots: seo.PublicRobots(resolved),
			OpenGraphTitle: resolved.SocialTitle, OpenGraphDescription: resolved.SocialDescription,
			TwitterTitle: resolved.TwitterTitle, TwitterDescription: resolved.TwitterDescription,
			SchemaType: schema,
		},
	}
	if schema != "" {
		page.Resolved.WebPageDescription = resolved.Description
	}
	changes, err := h.metadata.Page(ctx, page)
	if err != nil {
		return metadata.Overrides{}, fmt.Errorf("resolve public page metadata: %w", err)
	}
	return changes, nil
}

// A CMS Page used for a listing has social cards but no WebPage graph.
func (h *publicHandler) archiveMetadata(ctx context.Context, item storage.PublishedItem, canonical string, resolved *content.SEO) error {
	changes, err := h.pageMetadata(ctx, item, "core", "page", canonical, "", *resolved)
	if err != nil {
		return err
	}
	seo.ApplyDescriptions(resolved, changes)
	return nil
}

// metadataValidity belongs to one immutable render. Keep only the dependency
// tokens, never the hook input, response strings or request context.
type metadataValidity struct {
	expiresAt    time.Time
	dependencies []versionedDependency
	bytes        int
}

type versionedDependency struct {
	metadata.Dependency
	current func(context.Context, string) (string, error)
}

func (h *publicHandler) metadataValidity(changes metadata.Overrides) *metadataValidity {
	return newMetadataValidity(changes.ExpiresAt, changes.Dependencies, h.metadata.Version)
}

func newMetadataValidity(expiresAt time.Time, dependencies []metadata.Dependency, version func(context.Context, string) (string, error)) *metadataValidity {
	if expiresAt.IsZero() && len(dependencies) == 0 {
		return nil
	}
	// Account for the check and two string headers per token in the LRU.
	check := &metadataValidity{
		dependencies: make([]versionedDependency, len(dependencies)),
		bytes:        64 + 40*len(dependencies),
	}
	if !expiresAt.IsZero() {
		check.expiresAt = expiresAt.UTC()
	}
	for i, dep := range dependencies {
		check.bytes += len(dep.Key) + len(dep.Version)
		check.dependencies[i] = versionedDependency{metadata.Dependency{
			Key: strings.Clone(dep.Key), Version: strings.Clone(dep.Version),
		}, version}
	}
	return check
}

// and is valid while both are.
func (m *metadataValidity) and(other *metadataValidity) *metadataValidity {
	if m == nil {
		return other
	}
	if other == nil {
		return m
	}
	both := &metadataValidity{expiresAt: m.expiresAt, bytes: m.bytes + other.bytes, dependencies: slices.Concat(m.dependencies, other.dependencies)}
	if both.expiresAt.IsZero() || !other.expiresAt.IsZero() && other.expiresAt.Before(both.expiresAt) {
		both.expiresAt = other.expiresAt
	}
	return both
}

func (m *metadataValidity) current(ctx context.Context) (bool, error) {
	if !m.expiresAt.IsZero() && !time.Now().Before(m.expiresAt) {
		return false, nil
	}
	if len(m.dependencies) == 0 {
		return true, nil
	}
	ctx, cancel := context.WithTimeout(ctx, publicLookupTimeout)
	defer cancel()
	for _, dep := range m.dependencies {
		version, err := dep.current(ctx, dep.Key)
		if err != nil {
			return false, fmt.Errorf("check public metadata dependency: %w", err)
		}
		if version != dep.Version {
			return false, nil
		}
	}
	// A dependency read may itself cross the expiry boundary.
	return m.expiresAt.IsZero() || time.Now().Before(m.expiresAt), nil
}
