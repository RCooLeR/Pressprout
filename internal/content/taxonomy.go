package content

// TaxonomyPrefix reserves the public archive namespace on every site host.
const TaxonomyPrefix = "/_pressprout/terms/"

// TaxonomyArchivePath joins an already-normalized locale, kind and decoded
// slug. Like a stored article path, the result is escaped when used in a URL.
// TermLink is a category or tag of an article in the article's language: its label, its slug and
// the path of its public archive.
type TermLink struct {
	Label string
	Slug  string
	URL   string
}

func TaxonomyArchivePath(locale, kind, slug string) string {
	return TaxonomyPrefix + locale + "/" + kind + "/" + slug
}
