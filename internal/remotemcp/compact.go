package remotemcp

import (
	"bytes"
	"context"
	"encoding/json"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/RCooLeR/Pressprout/internal/contentservice"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

// An AI agent pays for every answer it reads, and again at each later step. Its
// connections therefore get short answers. Personal keys keep the complete
// documented shape, because programs read those answers.

// compactArticle is one row of listArticles for an agent. A published article
// without a newer draft needs no state.
type compactArticle struct {
	ContentID uuid.UUID `json:"content_id"`
	GardenID  uuid.UUID `json:"garden_id,omitzero"`
	TypeID    uuid.UUID `json:"type_id,omitzero"`
	Type      string    `json:"type"`
	Locale    string    `json:"locale"`
	Title     string    `json:"title"`
	Path      string    `json:"path,omitempty"`
	PublicURL string    `json:"public_url,omitempty"`
	State     string    `json:"state,omitempty"`
	LastPath  string    `json:"last_path,omitempty"`

	Author       string               `json:"author,omitempty"`
	PublishedAt  *time.Time           `json:"published_at,omitempty"`
	ModifiedAt   time.Time            `json:"modified_at,omitzero"`
	ScheduledAt  *time.Time           `json:"scheduled_at,omitempty"`
	Categories   []string             `json:"categories,omitempty"`
	Translations map[string]uuid.UUID `json:"translations,omitempty"`
}

type compactArticlePage struct {
	// PublicURLs gives the public address of each garden in the answer. An
	// article's address is that plus its path.
	PublicURLs map[uuid.UUID]string `json:"public_urls,omitempty"`
	Items      []compactArticle     `json:"items"`
	Next       uuid.UUID            `json:"next,omitzero"`
	Total      *int64               `json:"total,omitempty"`
	Page       int                  `json:"page,omitempty"`
	MaxPage    int                  `json:"max_page,omitempty"`

	// addresses tells that the site has a public origin, so that a published
	// article without an address is one that nobody can reach.
	addresses bool
}

func (p *compactArticlePage) add(item storage.EditorialItem) *compactArticle {
	row := compactArticle{ContentID: item.ContentID, GardenID: item.GardenID, TypeID: item.TypeID, Type: item.TypeKey, Locale: item.Locale, Title: item.Title, LastPath: item.LastPath}
	if item.Path != nil {
		row.Path = *item.Path
	}
	switch {
	case item.Trashed:
		row.State = "trashed"
	case item.PublishedRevision == nil:
		row.State = "draft"
	case item.Visibility != nil && *item.Visibility == "private":
		row.State = "private"
	case p.addresses && row.Path != "" && item.PublicURL == "":
		// For example in a closed garden.
		row.State = "published, but no visitor can open it"
	case *item.PublishedRevision != item.DraftRevision:
		row.State = "published, newer draft"
	}
	if item.PublicURL != "" {
		base, ok := strings.CutSuffix(strings.TrimSuffix(item.PublicURL, "/"), strings.TrimSuffix(row.Path, "/"))
		if known := p.PublicURLs[item.GardenID]; !ok || known != "" && known != base {
			// The address does not follow from the path, for example because a
			// language has another code in public addresses.
			row.PublicURL = item.PublicURL
		} else if known == "" {
			if p.PublicURLs == nil {
				p.PublicURLs = make(map[uuid.UUID]string)
			}
			p.PublicURLs[item.GardenID] = base
		}
	}
	p.Items = append(p.Items, row)
	return &p.Items[len(p.Items)-1]
}

func compactArticles(result contentservice.ListResult, addresses bool) compactArticlePage {
	page := compactArticlePage{Items: []compactArticle{}, addresses: addresses}
	if list := result.Keyset; list != nil {
		page.Next = list.Next
		for _, item := range list.Items {
			page.add(item)
		}
	}
	if list := result.Numbered; list != nil {
		page.Total, page.Page, page.MaxPage = &list.Total, list.Page, list.MaxPage
		for _, item := range list.Items {
			row := page.add(item.EditorialItem)
			row.Author, row.PublishedAt, row.ModifiedAt, row.ScheduledAt = item.Author, item.PublishedAt, item.ModifiedAt.Truncate(time.Second), item.ScheduledAt
			for _, term := range item.Categories {
				row.Categories = append(row.Categories, term.Label)
			}
			for _, other := range item.Translations {
				if row.Translations == nil {
					row.Translations = make(map[string]uuid.UUID)
				}
				row.Translations[other.Locale] = other.ContentID
			}
		}
	}
	return page
}

const minLiftedItems = 3

// liftCommon moves the members that every entry of "items" shares into one
// "every_item" object. Nothing is lost, and a list of one garden or language
// does not repeat it in each row.
func liftCommon(body []byte) ([]byte, bool) {
	var page map[string]json.RawMessage
	var items []map[string]json.RawMessage
	if json.Unmarshal(body, &page) != nil || page["every_item"] != nil || json.Unmarshal(page["items"], &items) != nil || len(items) < minLiftedItems {
		return nil, false
	}
	common := make(map[string]json.RawMessage)
	for name, value := range items[0] {
		shared := true
		for _, item := range items[1:] {
			if other, ok := item[name]; !ok || !bytes.Equal(bytes.TrimSpace(other), bytes.TrimSpace(value)) {
				shared = false
				break
			}
		}
		if shared {
			common[name] = value
		}
	}
	if len(common) == 0 || len(common) == len(items[0]) {
		return nil, false
	}
	// Keep the order that the service chose for the rest of each row.
	rows := make([]json.RawMessage, len(items))
	var raw []json.RawMessage
	if json.Unmarshal(page["items"], &raw) != nil {
		return nil, false
	}
	for i, row := range raw {
		short, err := withoutMembers(row, common)
		if err != nil {
			return nil, false
		}
		rows[i] = short
	}
	var err error
	if page["every_item"], err = json.Marshal(common); err != nil {
		return nil, false
	}
	if page["items"], err = json.Marshal(rows); err != nil {
		return nil, false
	}
	lifted, err := json.Marshal(page)
	return lifted, err == nil
}

func withoutMembers(row json.RawMessage, drop map[string]json.RawMessage) (json.RawMessage, error) {
	decoder := json.NewDecoder(bytes.NewReader(row))
	if _, err := decoder.Token(); err != nil {
		return nil, err
	}
	out := []byte{'{'}
	for decoder.More() {
		name, err := decoder.Token()
		if err != nil {
			return nil, err
		}
		var value json.RawMessage
		if err := decoder.Decode(&value); err != nil {
			return nil, err
		}
		if _, dropped := drop[name.(string)]; dropped {
			continue
		}
		key, err := json.Marshal(name)
		if err != nil {
			return nil, err
		}
		if len(out) > 1 {
			out = append(out, ',')
		}
		out = append(append(append(out, key...), ':'), value...)
	}
	return append(out, '}'), nil
}

// forAgents shortens the lists that a tool answers with.
func forAgents(handle mcp.ToolHandler) mcp.ToolHandler {
	return func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		result, err := handle(ctx, req)
		if err != nil || result == nil || result.IsError || len(result.Content) != 1 {
			return result, err
		}
		text, ok := result.Content[0].(*mcp.TextContent)
		if !ok || !strings.HasPrefix(text.Text, "{") {
			return result, nil
		}
		if lifted, ok := liftCommon([]byte(text.Text)); ok {
			short := *result
			short.Content = []mcp.Content{&mcp.TextContent{Text: string(lifted)}}
			if short.StructuredContent != nil {
				short.StructuredContent = json.RawMessage(lifted)
			}
			return &short, nil
		}
		return result, nil
	}
}

const (
	// maxOpenTreeNodes is the size up to which an agent sees the whole tree.
	maxOpenTreeNodes = 120
	openTreeLevels   = 2
	treeLegend       = "Title, path, languages, translation_group_id; children are indented. draft = not public, +n = closed, read it with under=<translation_group_id>."
)

type compactPageTree struct {
	Version          int64                 `json:"version"`
	Read             string                `json:"read"`
	Nodes            string                `json:"nodes"`
	Outside          string                `json:"outside,omitempty"`
	OutsideTruncated bool                  `json:"outside_truncated,omitempty"`
	OutsideNext      string                `json:"outside_next,omitempty"`
	Sections         []storage.SiteSection `json:"sections"`
}

// compactTree writes the tree as indented lines. A large tree shows two levels
// and closes the rest; under opens one branch. It reports an unknown branch.
func compactTree(tree storage.PageTree, under uuid.UUID) (compactPageTree, bool) {
	children := make(map[uuid.UUID][]storage.PageTreeNode)
	placed := make(map[uuid.UUID]bool, len(tree.Nodes))
	for _, node := range tree.Nodes {
		placed[node.GroupID] = true
	}
	for _, node := range tree.Nodes {
		parent := node.ParentID
		if !placed[parent] {
			parent = uuid.Nil // The account may not see the parent.
		}
		children[parent] = append(children[parent], node)
	}
	if under != uuid.Nil && !placed[under] {
		return compactPageTree{}, false
	}
	var count func(uuid.UUID) int
	count = func(parent uuid.UUID) int {
		total := len(children[parent])
		for _, node := range children[parent] {
			total += count(node.GroupID)
		}
		return total
	}
	open := count(under) <= maxOpenTreeNodes
	var text strings.Builder
	var write func(uuid.UUID, int)
	write = func(parent uuid.UUID, depth int) {
		for _, node := range children[parent] {
			text.WriteString(strings.Repeat(" ", depth) + treeLine(node))
			below := count(node.GroupID)
			if below > 0 && !open && depth+1 >= openTreeLevels {
				text.WriteString(" +" + strconv.Itoa(below) + "\n")
				continue
			}
			text.WriteByte('\n')
			write(node.GroupID, depth+1)
		}
	}
	write(under, 0)
	out := compactPageTree{Version: tree.Version, Read: treeLegend, Nodes: strings.TrimSuffix(text.String(), "\n"),
		OutsideTruncated: tree.OutsideTruncated, OutsideNext: tree.OutsideNext, Sections: tree.Sections}
	outside := make([]string, len(tree.Outside))
	for i, node := range tree.Outside {
		outside[i] = treeLine(node)
	}
	out.Outside = strings.Join(outside, "\n")
	return out, true
}

func treeLine(node storage.PageTreeNode) string {
	title, path, public := "", "", false
	locales := make([]string, len(node.Items))
	for i, item := range node.Items {
		locales[i] = item.Locale
		if item.PublishedRevision > 0 && !public || title == "" {
			title, path, public = item.Title, item.Path, item.PublishedRevision > 0
		}
	}
	line := strings.Join(strings.Fields(title+" "+path+" "+strings.Join(locales, ",")), " ") + " " + node.GroupID.String()
	if !public {
		line += " draft"
	}
	return line
}
