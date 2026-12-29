package remotemcp

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/RCooLeR/Pressprout/internal/storage"
)

type gardenSummaryView struct {
	GardenID       uuid.UUID `json:"garden_id"`
	Key            string    `json:"key"`
	Name           string    `json:"name"`
	Main           bool      `json:"main"`
	ParentGardenID uuid.UUID `json:"parent_garden_id,omitempty"`
	FullAddress    string    `json:"full_address,omitempty"`
	State          string    `json:"state"`
}

func (s *Server) registerGardenTools(server toolRegistrar, c caller, grant callerGrant) {
	if len(grant.Access.Capabilities()) == 0 {
		return
	}
	readonly := &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: new(false)}
	server.AddTool(&mcp.Tool{
		Name:        "list_gardens",
		Description: "List the gardens your account can access, with each garden's garden_id, key, name, address prefix, and state. Pass garden_id (or garden) to garden-scoped tools such as createDraft, upload_media, listTaxonomyTerms, and redirect tools when your account reaches multiple gardens.",
		InputSchema: objectSchema(nil),
		Annotations: readonly,
	}, func(ctx context.Context, _ *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		live, err := s.readCallerGrant(ctx, c)
		if err != nil {
			return toolFailure("Gardens are unavailable."), nil
		}
		all, allowed := callerAccessibleGardens(live.Access)
		if !all && len(allowed) == 0 {
			return jsonResult(map[string]any{"gardens": []gardenSummaryView{}})
		}
		gardens, err := s.Store.ListGardens(ctx, s.Site)
		if err != nil {
			return toolFailure("Could not list gardens."), nil
		}
		out := make([]gardenSummaryView, 0, len(gardens))
		for _, g := range gardens {
			if !all && !slices.Contains(allowed, g.GardenID) {
				continue
			}
			out = append(out, gardenSummaryView{
				GardenID:       g.GardenID,
				Key:            g.Key,
				Name:           g.Name,
				Main:           g.Main,
				ParentGardenID: g.ParentGardenID,
				FullAddress:    g.FullAddress,
				State:          g.EffectiveState,
			})
		}
		return jsonResult(map[string]any{"gardens": out})
	})
}

// callerAccessibleGardens returns the union of gardens across every non-empty
// grant held by acc.
func callerAccessibleGardens(acc storage.Access) (bool, []uuid.UUID) {
	var ids []uuid.UUID
	for _, g := range acc.Grants() {
		if g.AllGardens {
			return true, nil
		}
		for _, id := range g.EffectiveGardens() {
			if !slices.Contains(ids, id) {
				ids = append(ids, id)
			}
		}
	}
	return false, ids
}

// formatGardenChoices renders a compact, actionable list of gardens with names,
// keys, and UUIDs so an agent can immediately pass the right garden_id.
func (s *Server) formatGardenChoices(ctx context.Context, gardenIDs []uuid.UUID) string {
	if s.Store == nil || len(gardenIDs) == 0 {
		return ""
	}
	gardens, err := s.Store.ListGardens(ctx, s.Site)
	if err != nil {
		parts := make([]string, 0, len(gardenIDs))
		for _, id := range gardenIDs {
			parts = append(parts, id.String())
		}
		return strings.Join(parts, ", ")
	}
	byID := make(map[uuid.UUID]storage.Garden, len(gardens))
	for _, g := range gardens {
		byID[g.GardenID] = g
	}
	parts := make([]string, 0, len(gardenIDs))
	for _, id := range gardenIDs {
		if g, ok := byID[id]; ok {
			parts = append(parts, fmt.Sprintf("%s (key=%q, garden_id=%q)", g.Name, g.Key, g.GardenID.String()))
		} else {
			parts = append(parts, fmt.Sprintf("garden_id=%q", id.String()))
		}
	}
	return strings.Join(parts, "; ")
}

// resolvePlaceGarden resolves an optional explicit garden_id / garden string
// for a Place-scoped capability. When omitted:
//   - an all-gardens grant defaults to the main garden (s.HostID);
//   - a grant covering exactly one garden selects that garden automatically;
//   - a grant covering 2+ specific gardens refuses with the names and IDs of
//     each available garden so the agent can retry cleanly.
func (s *Server) resolvePlaceGarden(ctx context.Context, acc storage.Access, need storage.Capability, explicitID uuid.UUID, rawGarden string, deniedMsg string) (uuid.UUID, string) {
	if explicitID != uuid.Nil {
		g, err := s.Store.Garden(ctx, s.Site, explicitID)
		if err != nil {
			return uuid.Nil, "Garden not found."
		}
		allowed := acc.Place(need, s.gardenPlace(g.GardenID))
		if need == storage.CapMedia {
			allowed = acc.MediaIn(s.gardenPlace(g.GardenID))
		}
		if !allowed {
			return uuid.Nil, deniedMsg
		}
		return g.GardenID, ""
	}
	if strings.TrimSpace(rawGarden) != "" {
		gid, err := s.resolveGarden(ctx, rawGarden)
		if err != nil {
			return uuid.Nil, "Garden not found."
		}
		allowed := acc.Place(need, s.gardenPlace(gid))
		if need == storage.CapMedia {
			allowed = acc.MediaIn(s.gardenPlace(gid))
		}
		if !allowed {
			return uuid.Nil, deniedMsg
		}
		return gid, ""
	}
	var allGardens bool
	var allowed []uuid.UUID
	if need == storage.CapMedia {
		allGardens, allowed = acc.MediaGardens()
	} else {
		allGardens, allowed = acc.PlaceGardens(need)
	}
	if allGardens {
		return s.HostID, ""
	}
	switch len(allowed) {
	case 0:
		return uuid.Nil, deniedMsg
	case 1:
		return allowed[0], ""
	default:
		choices := s.formatGardenChoices(ctx, allowed)
		return uuid.Nil, "Multiple gardens are in reach; pass garden_id (or garden, see list_gardens): " + choices + "."
	}
}

// resolveDraftGarden selects the target garden for createDraft when garden_id
// is omitted: a single eligible garden is auto-selected, and 2+ eligible gardens
// return an actionable message naming them. For all gardens it names none, and
// storage takes the main garden, as for the desk and for keys. That is not the
// garden of this host when the process serves a garden with a host of its own.
func (s *Server) resolveDraftGarden(ctx context.Context, acc storage.Access, locale string, typeID uuid.UUID) (uuid.UUID, string) {
	allGardens, allowed := acc.Reach(storage.CapContent).Narrow(locale).NarrowType(typeID).GardenFilter()
	if allGardens {
		return uuid.Nil, ""
	}
	eligible := make([]uuid.UUID, 0, len(allowed))
	for _, gid := range allowed {
		if acc.CoversDraftCreate(gid, locale, typeID) {
			eligible = append(eligible, gid)
		}
	}
	switch len(eligible) {
	case 0:
		return uuid.Nil, ""
	case 1:
		return eligible[0], ""
	default:
		choices := s.formatGardenChoices(ctx, eligible)
		return uuid.Nil, "Multiple gardens are available for this draft; pass garden_id (see list_gardens): " + choices + "."
	}
}

// resolveTaxonomyGarden selects the target garden for listTaxonomyTerms when
// garden_id is omitted: all-gardens (or site-wide taxonomy) defaults to main,
// a single covered garden for locale is auto-selected, and 2+ gardens return an
// actionable message naming them.
func (s *Server) resolveTaxonomyGarden(ctx context.Context, acc storage.Access, locale string) (uuid.UUID, string) {
	if acc.Site(storage.CapTaxonomy) {
		return s.HostID, ""
	}
	allGardens, allowed := acc.Reach(storage.CapReadDraft).Narrow(locale).GardenFilter()
	if allGardens {
		return s.HostID, ""
	}
	eligible := make([]uuid.UUID, 0, len(allowed))
	for _, gid := range allowed {
		if acc.CoversLocaleInGarden(storage.CapReadDraft, gid, locale) {
			eligible = append(eligible, gid)
		}
	}
	switch len(eligible) {
	case 0:
		return uuid.Nil, "Taxonomy terms are unavailable for this locale and garden. Check list_gardens and pass garden_id."
	case 1:
		return eligible[0], ""
	default:
		choices := s.formatGardenChoices(ctx, eligible)
		return uuid.Nil, "Multiple gardens are in reach for this locale; pass garden_id (see list_gardens): " + choices + "."
	}
}
