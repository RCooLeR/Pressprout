package remotemcp

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/RCooLeR/Pressprout/internal/storage"
)

// A campaign is a proposal: a person with the right to publish launches all of
// its pages together or none of them. Proposing one changes nothing public, so
// an agent needs only the right to write each page. Launching has no tool.

// campaignLead is the time until a campaign without publish_at would go live by
// itself, once authorized. A person can launch it at any moment before.
const campaignLead = 7 * 24 * time.Hour

const campaignInputBytes = 256 << 10

type campaignPage struct {
	ContentID  uuid.UUID  `json:"content_id"`
	IfMatch    string     `json:"if_match"`
	Path       string     `json:"path"`
	Visibility string     `json:"visibility"`
	Withdraw   bool       `json:"withdraw"`
	EndAt      *time.Time `json:"end_at"`
}

type campaignInput struct {
	Title      string         `json:"title"`
	CampaignID uuid.UUID      `json:"campaign_id"`
	PublishAt  *time.Time     `json:"publish_at"`
	Pages      []campaignPage `json:"pages"`
}

type campaignPageView struct {
	ContentID  uuid.UUID                   `json:"content_id"`
	Title      string                      `json:"title"`
	Locale     string                      `json:"locale"`
	Action     string                      `json:"action"`
	Revision   int64                       `json:"revision,omitempty"`
	Path       string                      `json:"path,omitempty"`
	Outcome    string                      `json:"outcome,omitempty"`
	Reason     string                      `json:"failure_reason,omitempty"`
	Unprepared []storage.UnpreparedPicture `json:"unprepared_pictures,omitempty"`
}

type campaignView struct {
	ID        uuid.UUID          `json:"campaign_id"`
	Title     string             `json:"title"`
	Status    string             `json:"status"`
	PublishAt *time.Time         `json:"publish_at,omitempty"`
	Pages     []campaignPageView `json:"pages,omitempty"`
	Message   string             `json:"message,omitempty"`
}

func campaignStatus(summary storage.CampaignSummary) string {
	if summary.AuthorizedAt == nil {
		return "waiting for a person"
	}
	return "authorized"
}

func viewCampaign(campaign storage.EditorialCampaign) campaignView {
	view := campaignView{ID: campaign.ID, Title: campaign.Title, Status: campaignStatus(campaign.CampaignSummary)}
	for _, member := range campaign.Members {
		page := campaignPageView{ContentID: member.ContentID, Title: member.Title, Locale: member.Locale, Action: member.Action, Outcome: member.Outcome, Reason: member.FailureReason}
		if member.Action != "withdraw" {
			page.Revision, page.Path = member.Revision, member.Path
		}
		view.Pages = append(view.Pages, page)
		if view.PublishAt == nil || member.DueAt.Before(*view.PublishAt) {
			due := member.DueAt
			view.PublishAt = &due
		}
	}
	return view
}

func (s *Server) registerCampaignTools(server toolRegistrar, c caller, grant callerGrant) {
	if grant.Access.Anywhere(storage.CapReadDraft) {
		readonly := &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: new(false)}
		server.AddTool(&mcp.Tool{
			Name:        "list_campaigns",
			Description: "List campaigns, newest first: several pages that go live together. Each has a status. Continue with after=next.",
			InputSchema: objectSchema(map[string]any{"after": map[string]any{"type": "string", "format": "uuid"}}),
			Annotations: readonly,
		}, func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			return s.listCampaigns(ctx, c, req.Params.Arguments), nil
		})
		server.AddTool(&mcp.Tool{
			Name:        "get_campaign",
			Description: "Read one campaign: its pages, whether a person authorized it, and after the launch the outcome of each page.",
			InputSchema: objectSchema(map[string]any{"campaign_id": map[string]any{"type": "string", "format": "uuid"}}, "campaign_id"),
			Annotations: readonly,
		}, func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			return s.getCampaign(ctx, c, req.Params.Arguments), nil
		})
	}
	if grant.Access.Anywhere(storage.CapContent) && grant.CanMutatePublic() {
		page := objectSchema(map[string]any{
			"content_id": map[string]any{"type": "string", "format": "uuid"},
			"if_match":   map[string]any{"type": "string", "description": "Optional etag of the page. A page that changed since then is refused."},
			"path":       map[string]any{"type": "string", "description": "Public path. Needed only for a page that was never published."},
			"visibility": map[string]any{"type": "string", "enum": []string{"public", "private"}, "description": "Defaults to the current visibility, or public."},
			"withdraw":   map[string]any{"type": "boolean", "description": "Take the page offline instead of publishing its draft."},
			"end_at":     map[string]any{"type": "string", "format": "date-time", "description": "Optional time at which the page goes offline again."},
		}, "content_id")
		maxMembers := s.limits().MaxCampaignMembers
		server.AddTool(&mcp.Tool{
			Name: "propose_campaign",
			Description: fmt.Sprintf("Propose that 2 to %d pages go live together, with their current drafts. Use it instead of one publish request per page: a person confirms once, and all pages go live or none. ", maxMembers) +
				"Every page is checked now, and a refusal names the page and the reason. Nothing is published. Repeat campaign_id from the answer only to retry the same proposal.",
			InputSchema: objectSchema(map[string]any{
				"title":       map[string]any{"type": "string", "maxLength": 255, "description": "What the person who decides reads first."},
				"publish_at":  map[string]any{"type": "string", "format": "date-time", "description": "When the pages go live after a person authorized the campaign. Leave it out if they should go live as soon as somebody launches it."},
				"campaign_id": map[string]any{"type": "string", "format": "uuid"},
				"pages":       map[string]any{"type": "array", "minItems": 2, "maxItems": maxMembers, "items": page},
			}, "title", "pages"),
			Annotations: &mcp.ToolAnnotations{DestructiveHint: new(false), IdempotentHint: false, OpenWorldHint: new(false)},
		}, func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			return s.proposeCampaign(ctx, c, req.Params.Arguments), nil
		})
	}
}

const campaignsUnavailable = "Campaigns are unavailable."

func (s *Server) listCampaigns(ctx context.Context, c caller, raw []byte) *mcp.CallToolResult {
	in, ok := decodeListTool[struct {
		After uuid.UUID `json:"after"`
	}](raw, 1<<10)
	if !ok {
		return toolFailure("Provide after as the next value of the previous page, or no arguments.")
	}
	live, err := s.readCallerGrant(ctx, c)
	if err != nil || !live.Access.Anywhere(storage.CapReadDraft) {
		return toolFailure(campaignsUnavailable)
	}
	const pageSize = 20
	items, err := s.Store.EditorialCampaigns(ctx, live.EditorialScope(s.Site, storage.CapReadDraft), in.After, pageSize+1)
	if err != nil {
		return toolFailure(campaignsUnavailable)
	}
	answer := map[string]any{}
	if len(items) > pageSize {
		items = items[:pageSize]
		answer["next"] = items[pageSize-1].ID
	}
	views := make([]campaignView, len(items))
	for i, item := range items {
		views[i] = campaignView{ID: item.ID, Title: item.Title, Status: campaignStatus(item)}
	}
	answer["campaigns"] = views
	return jsonAnswer(answer)
}

func (s *Server) getCampaign(ctx context.Context, c caller, raw []byte) *mcp.CallToolResult {
	in, ok := decodeTool[struct {
		ID uuid.UUID `json:"campaign_id"`
	}](raw, 1<<10)
	if !ok || in.ID == uuid.Nil {
		return toolFailure("Provide campaign_id.")
	}
	live, err := s.readCallerGrant(ctx, c)
	if err != nil || !live.Access.Anywhere(storage.CapReadDraft) {
		return toolFailure(campaignsUnavailable)
	}
	campaign, err := s.Store.EditorialCampaign(ctx, live.EditorialScope(s.Site, storage.CapReadDraft), in.ID)
	if errors.Is(err, storage.ErrNotFound) {
		return toolFailure("There is no such campaign, or it contains a page that your account cannot read.")
	}
	if err != nil {
		return toolFailure(campaignsUnavailable)
	}
	return jsonAnswer(viewCampaign(campaign))
}

func (s *Server) proposeCampaign(ctx context.Context, c caller, raw []byte) *mcp.CallToolResult {
	maxMembers := s.limits().MaxCampaignMembers
	inputLimit := max(campaignInputBytes, maxMembers*1536)
	in, ok := decodeTool[campaignInput](raw, inputLimit)
	if !ok || in.Title == "" || len(in.Pages) < 2 || len(in.Pages) > maxMembers {
		return toolFailure(fmt.Sprintf("Provide a title and 2 to %d pages, each with its content_id. Use publish for a single page.", maxMembers))
	}
	live, err := s.readCallerGrant(ctx, c)
	if err != nil || !live.Access.Anywhere(storage.CapContent) || !live.CanMutatePublic() {
		return toolFailure(campaignsUnavailable)
	}
	general, err := s.Store.SiteGeneral(ctx, s.Site)
	if err != nil {
		return toolFailure(campaignsUnavailable)
	}
	due := time.Now().Add(campaignLead).UTC().Truncate(time.Minute)
	if in.PublishAt != nil {
		due = in.PublishAt.UTC()
	}
	proposal := storage.CampaignProposal{ID: in.CampaignID, Title: in.Title}
	if proposal.ID == uuid.Nil {
		if proposal.ID, err = uuid.NewV7(); err != nil {
			return toolFailure(campaignsUnavailable)
		}
	}
	for _, page := range in.Pages {
		if slices.ContainsFunc(proposal.Actions, func(action storage.CampaignAction) bool { return action.ContentID == page.ContentID }) {
			return toolFailure(fmt.Sprintf("Page %s is in the list twice.", page.ContentID))
		}
		action, problem := s.campaignAction(ctx, live, page)
		if problem != "" {
			return toolFailure(problem)
		}
		action.DueAt, action.EndAt, action.Timezone = due, page.EndAt, general.Dates().Location().String()
		proposal.Actions = append(proposal.Actions, action)
	}
	campaign, err := s.Store.ProposeCampaign(ctx, s.Site, s.HostID, live.ActorID, proposal)
	if err != nil {
		return toolFailure(campaignProblem(err))
	}
	view := viewCampaign(campaign)
	missing := false
	for i := range view.Pages {
		page := &view.Pages[i]
		if page.Action == "withdraw" {
			continue
		}
		if page.Unprepared, err = s.Store.UnpreparedPictures(ctx, s.Site, page.ContentID, page.Revision, live.Access); err != nil {
			return toolFailure("The campaign was proposed. Read it with get_campaign.")
		}
		missing = missing || len(page.Unprepared) > 0
	}
	view.Message = "Nothing is public yet. A person with the right to publish finds the campaign in the approval inbox and in the calendar of the desk, and can carry it out at once or authorize it for publish_at. Check the result with get_campaign."
	if missing {
		view.Message += " Visitors will not see the unprepared pictures until somebody with the media right prepares them."
	}
	return jsonAnswer(view)
}

// campaignAction fills in what the current state of a page answers, so that an
// agent names a page and the launch still pins exactly what it proposed.
func (s *Server) campaignAction(ctx context.Context, live callerGrant, page campaignPage) (storage.CampaignAction, string) {
	action := storage.CampaignAction{ContentID: page.ContentID}
	status, err := s.Store.ContentStatus(ctx, s.Site, page.ContentID)
	if err != nil || status.Trashed || !live.Access.Item(storage.CapContent, status.Target()) {
		return action, fmt.Sprintf("Page %s does not exist, is in the trash, or cannot be edited by your account.", page.ContentID)
	}
	if page.IfMatch != "" {
		if version, ok := parseVersionTag(page.IfMatch, 1); !ok || version != status.Version {
			return action, fmt.Sprintf("Page %s changed since you read it. Its etag is %s. Read it again before proposing it.", page.ContentID, strongDraftTag(status.Version))
		}
	}
	action.ExpectedVersion = status.Version
	if action.ExpectedGeneration, err = s.Store.PublicationScheduleGeneration(ctx, s.Site, page.ContentID); err != nil {
		return action, campaignsUnavailable
	}
	action.Action = "publish"
	if status.PublishedRevision != nil {
		action.Action = "replace"
		action.ExpectedPublicRevision, action.ExpectedPublicationGeneration = *status.PublishedRevision, status.Generation
	}
	if page.Withdraw {
		if status.PublishedRevision == nil {
			return action, fmt.Sprintf("Page %s is not published, so it cannot be withdrawn.", page.ContentID)
		}
		action.Action = "withdraw"
		return action, ""
	}
	action.Revision, action.Path, action.Visibility = status.DraftRevision, page.Path, page.Visibility
	if action.Path == "" {
		if status.Path != nil {
			action.Path = *status.Path
		} else {
			action.Path = status.LastPath
		}
	}
	if action.Path == "" {
		return action, fmt.Sprintf("Page %s was never published. Give it a path.", page.ContentID)
	}
	if action.Visibility == "" {
		action.Visibility = "public"
		if status.Visibility != nil {
			action.Visibility = *status.Visibility
		}
	}
	return action, ""
}

func campaignProblem(err error) string {
	if member, ok := errors.AsType[*storage.CampaignMemberError](err); ok {
		return fmt.Sprintf("Page %s: %s", member.ContentID, member.Error())
	}
	if conflict, ok := errors.AsType[*storage.CampaignPathConflict](err); ok {
		return conflict.Error()
	}
	if reason := storage.RefusalReason(err); reason != "" {
		return reason
	}
	switch {
	case errors.Is(err, storage.ErrConflict):
		return "This campaign_id belongs to another proposal. Leave it out for a new campaign."
	case errors.Is(err, storage.ErrInvalid):
		return "The campaign is not valid. Check the title, publish_at (in the future), end_at (after publish_at) and the paths."
	case errors.Is(err, storage.ErrNotFound):
		return "One of the pages no longer exists or cannot be edited by your account."
	}
	return "The campaign could not be proposed."
}
