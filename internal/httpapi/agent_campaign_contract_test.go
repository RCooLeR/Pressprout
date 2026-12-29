package httpapi

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/storage"
)

type agentCampaign struct {
	ID        uuid.UUID `json:"campaign_id"`
	Status    string
	PublishAt time.Time `json:"publish_at"`
	Message   string
	Pages     []struct {
		ContentID uuid.UUID `json:"content_id"`
		Action    string
		Path      string
		Revision  int64
		Outcome   string
	}
}

// TestAgentCampaignContract lets an agent propose that many pages go live
// together. It names a page that cannot, publishes nothing, and one person's
// launch publishes all of them.
func TestAgentCampaignContract(t *testing.T) {
	site := newAgentSite(t)
	admin := site.administrator("campaign-admin")
	site.languages(site.installed.HostID, nil, "en", "ja")
	north := site.garden(admin, "north")
	site.role("writer", "content", "agents")
	writer := site.person("campaign-writer", grantIn("custom:writer", nil))
	var pages []map[string]any
	var ids []uuid.UUID
	for i := range 17 {
		garden := site.installed.HostID
		if i%2 == 1 {
			garden = north
		}
		page := site.page(writer.id, garden, "en", fmt.Sprintf("page-%d", i))
		ids = append(ids, page.ContentID)
		pages = append(pages, map[string]any{"content_id": page.ContentID, "path": fmt.Sprintf("/page-%d", i), "if_match": `"1"`})
	}
	// One of them is live already and gets its new draft, at its present address.
	_, err := site.store.Publish(site.ctx, storage.PublishInput{PublicationChange: storage.PublicationChange{SiteID: site.installed.SiteID, ContentID: ids[0], ActorID: admin.id, ExpectedVersion: 1},
		HostID: site.installed.HostID, Revision: 1, Path: "/live", Visibility: "public"})
	site.must(err)
	_, err = site.store.SaveDraft(site.ctx, storage.SaveDraftInput{ContentID: ids[0], TypeID: site.installed.PageTypeID, EditorID: admin.id, ExpectedVersion: 2, Title: "New text", Slug: "page-0", Body: []byte(`[]`)})
	site.must(err)
	pages[0] = map[string]any{"content_id": ids[0]}

	agent := writer.connect("content")
	if tools := agent.tools(""); !tools["propose_campaign"] || !tools["get_campaign"] || tools["publish"] {
		t.Fatal("the writer's agent has the wrong tools")
	}
	propose := func(title string, list []map[string]any) map[string]any {
		return map[string]any{"title": title, "pages": list}
	}
	with := func(index int, page map[string]any) []map[string]any {
		list := slices.Clone(pages)
		list[index] = page
		return list
	}
	agent.refused("propose_campaign", propose("One", pages[:1]), "Use publish for a single page")
	agent.refused("propose_campaign", propose("Twice", append(slices.Clone(pages), pages[3])), "in the list twice")
	agent.refused("propose_campaign", propose("Path", with(5, map[string]any{"content_id": ids[5]})), ids[5].String()+" was never published. Give it a path.")
	agent.refused("propose_campaign", propose("Stale", with(5, map[string]any{"content_id": ids[5], "path": "/x", "if_match": `"9"`})), ids[5].String()+" changed since you read it")
	agent.refused("propose_campaign", propose("Offline", with(5, map[string]any{"content_id": ids[5], "withdraw": true})), "is not published")
	agent.refused("propose_campaign", propose("Garden", with(4, map[string]any{"content_id": ids[4], "path": "/north/page"})), ids[4].String()+": “page-4”: path conflicts with a garden address")
	agent.refused("propose_campaign", propose("Same", with(4, map[string]any{"content_id": ids[4], "path": "/page-2"})), "overlap at /page-2")
	agent.refused("propose_campaign", propose("Nobody", with(4, map[string]any{"content_id": uuid.New(), "path": "/x"})), "does not exist")
	agent.refused("propose_campaign", map[string]any{"title": "Past", "pages": pages, "publish_at": "2020-01-01T00:00:00Z"}, "in the future")

	var campaign agentCampaign
	agent.call("propose_campaign", propose("Autumn", pages), &campaign)
	if len(campaign.Pages) != 17 || campaign.Status != "waiting for a person" || !strings.Contains(campaign.Message, "Nothing is public yet") || time.Until(campaign.PublishAt) < 6*24*time.Hour {
		t.Fatalf("campaign: %+v", campaign)
	}
	for _, page := range campaign.Pages {
		if page.ContentID == ids[0] && (page.Action != "replace" || page.Path != "/live" || page.Revision != 2) || page.ContentID != ids[0] && page.Action != "publish" {
			t.Fatalf("page: %+v", page)
		}
	}
	public := func() int {
		t.Helper()
		count := 0
		for _, id := range ids {
			status, err := site.store.ContentStatus(site.ctx, site.installed.SiteID, id)
			site.must(err)
			if status.PublishedRevision != nil && *status.PublishedRevision == status.DraftRevision {
				count++
			}
		}
		return count
	}
	if count := public(); count != 0 {
		t.Fatalf("the proposal published %d pages", count)
	}

	// An account of one garden cannot propose or see pages of another.
	local := site.person("campaign-north", grantIn("custom:writer", []uuid.UUID{north})).connect("content")
	local.refused("propose_campaign", propose("Foreign", pages), "cannot be edited by your account")
	local.refused("get_campaign", map[string]any{"campaign_id": campaign.ID}, "cannot read")
	var list struct{ Campaigns []agentCampaign }
	local.call("list_campaigns", nil, &list)
	if len(list.Campaigns) != 0 {
		t.Fatalf("another garden's campaigns: %+v", list)
	}
	agent.call("list_campaigns", nil, &list)
	if len(list.Campaigns) != 1 || list.Campaigns[0].ID != campaign.ID || len(list.Campaigns[0].Pages) != 0 {
		t.Fatalf("campaigns: %+v", list)
	}

	// The writer cannot launch it, a person with the right does so once.
	launch := "/api/v1/editorial-campaigns/" + campaign.ID.String() + "/launch"
	site.desk(http.MethodPost, launch, writer.token, "", nil, 403)
	site.desk(http.MethodPost, launch, admin.token, "", nil, 200)
	if count := public(); count != 17 {
		t.Fatalf("the launch published %d pages", count)
	}
	agent.call("get_campaign", map[string]any{"campaign_id": campaign.ID}, &campaign)
	if campaign.Status != "authorized" || slices.ContainsFunc(campaign.Pages, func(page struct {
		ContentID uuid.UUID `json:"content_id"`
		Action    string
		Path      string
		Revision  int64
		Outcome   string
	}) bool {
		return page.Outcome == ""
	}) {
		t.Fatalf("after the launch: %+v", campaign)
	}
}

// TestStartToolsContract lists a few tools and reaches every other one through
// find_tools, with the same rights and approvals as a direct call.
func TestStartToolsContract(t *testing.T) {
	site := newAgentSite(t)
	admin := site.administrator("start-admin")
	agent := admin.connect(storage.AgentScopeNames()...)
	size := func(query string) int { return len(agent.send("tools/list", map[string]any{}, query)) }
	all, start := agent.tools(""), agent.tools("?profile=start")
	if len(start) > 20 || !start["find_tools"] || !start["save_article"] || start["listRedirects"] || all["find_tools"] {
		t.Fatalf("%d of %d tools: %v", len(start), len(all), start)
	}
	if full, small := size(""), size("?profile=start"); small*3 > full {
		t.Fatalf("the start list has %d of %d characters", small, full)
	}
	agent.query = "?profile=start"
	var names map[string][]string
	agent.call("find_tools", nil, &names)
	reached := map[string]bool{}
	for _, group := range names {
		for _, name := range group {
			reached[name] = true
		}
	}
	for name := range all {
		if !start[name] && !reached[name] {
			t.Errorf("%s is out of reach", name)
		}
	}
	var found struct {
		Tools []struct {
			Name, Use, Description string
			Input                  json.RawMessage
		}
		Unknown []string
	}
	agent.call("find_tools", map[string]any{"query": "campaigns"}, &found)
	if len(found.Tools) < 3 || !slices.ContainsFunc(found.Tools, func(tool struct {
		Name, Use, Description string
		Input                  json.RawMessage
	}) bool {
		return tool.Name == "propose_campaign" && tool.Use == "use_write_tool" && tool.Input == nil
	}) {
		t.Fatalf("found: %+v", found)
	}
	agent.call("find_tools", map[string]any{"names": []string{"trashArticle", "nothing"}}, &found)
	if len(found.Tools) != 1 || len(found.Tools[0].Input) < 20 || !slices.Equal(found.Unknown, []string{"nothing"}) {
		t.Fatalf("details: %+v", found)
	}

	agent.call("use_read_tool", map[string]any{"name": "list_campaigns"}, nil)
	page := site.page(admin.id, site.installed.HostID, "en", "start")
	trash := map[string]any{"content_id": page.ContentID, "if_match": `"1"`}
	agent.refused("use_read_tool", map[string]any{"name": "trashArticle", "arguments": trash}, "use_write_tool")
	agent.refused("use_write_tool", map[string]any{"name": "list_campaigns"}, "use_read_tool")
	agent.refused("use_write_tool", map[string]any{"name": "save_article", "arguments": map[string]any{}}, "directly")
	agent.refused("use_write_tool", map[string]any{"name": "dropDatabase"}, "no tool")
	var request struct{ Status string }
	agent.call("use_write_tool", map[string]any{"name": "trashArticle", "arguments": trash}, &request)
	if request.Status != "pending" {
		t.Fatalf("trashing skipped the approval: %+v", request)
	}
	// The rights of the connection decide what can be found.
	reader := admin.connect("content")
	reader.query = "?profile=start"
	reader.refused("use_write_tool", map[string]any{"name": "trashArticle", "arguments": trash}, "no tool")
}
