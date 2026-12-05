package content

// PageTreeLink is a page of the page tree published in the page's language.
// URL is the escaped canonical path. Current marks the page being shown and
// Active the shown page and its ancestors.
type PageTreeLink struct {
	Title    string
	URL      string
	Current  bool
	Active   bool
	Children []PageTreeLink
}

// PageTreeView is the shown page's place in the page tree: its published
// ancestors from the top, its siblings with itself, and its children.
type PageTreeView struct {
	Ancestors []PageTreeLink
	Siblings  []PageTreeLink
	Children  []PageTreeLink
}

// SiteSectionView is the site section a page belongs to. Title and URL are the
// root page's in the page's language. Layout and TokenSet are the inherited
// choices before the theme applies its defaults. Menu is the section's
// navigation: a saved menu, or its pages. Pages lists the published pages
// below the root.
type SiteSectionView struct {
	Key      string
	Title    string
	URL      string
	Layout   string
	TokenSet string
	Menu     []NavigationLink
	Pages    []PageTreeLink
}
