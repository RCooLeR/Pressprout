package importer

import (
	"cmp"
	"context"
	"io"
	"slices"
)

type ClassicMenuSource struct {
	Slug  string `json:"slug"`
	Items int    `json:"items"`
}

type BlockMenuSource struct {
	ID    int64  `json:"id"`
	Slug  string `json:"slug,omitempty"`
	Title string `json:"title,omitempty"`
}

type WordPressMenuSources struct {
	Classic []ClassicMenuSource `json:"classic"`
	Block   []BlockMenuSource   `json:"block"`
}

// ListWordPressMenus finds the selectors used by the menu compiler in one
// pass. The compiler parses the block tree and resolves article targets
// only for the selected menu. Protected and unpublished block posts are omitted.
func ListWordPressMenus(ctx context.Context, input io.Reader) (WordPressMenuSources, error) {
	menus := WordPressMenuSources{Classic: []ClassicMenuSource{}, Block: []BlockMenuSource{}}
	counts := make(map[string]int)
	err := walkWXR(input, nil, func(id int64, item sourceItem) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		switch item.Type {
		case "wp_navigation":
			if item.Status == "publish" && !item.Protected {
				menus.Block = append(menus.Block, BlockMenuSource{ID: id, Slug: item.Slug, Title: item.Title})
			}
		case "nav_menu_item":
			seen := make(map[string]bool)
			for _, term := range item.Terms {
				if term.Domain == "nav_menu" && term.Key != "" && !seen[term.Key] {
					seen[term.Key] = true
					counts[term.Key]++
				}
			}
		}
		return nil
	})
	if err != nil {
		return WordPressMenuSources{}, err
	}
	for slug, items := range counts {
		menus.Classic = append(menus.Classic, ClassicMenuSource{Slug: slug, Items: items})
	}
	slices.SortFunc(menus.Classic, func(a, b ClassicMenuSource) int { return cmp.Compare(a.Slug, b.Slug) })
	slices.SortFunc(menus.Block, func(a, b BlockMenuSource) int { return cmp.Compare(a.ID, b.ID) })
	return menus, ctx.Err()
}
