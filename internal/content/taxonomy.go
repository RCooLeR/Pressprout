package content

// TaxonomyPrefix reserves the public archive namespace on every site host.
const TaxonomyPrefix = "/_pressprout/terms/"

// TaxonomyArchivePath joins an already-normalized locale, kind and decoded
// slug. Like a stored article path, the result is escaped when used in a URL.
func TaxonomyArchivePath(locale, kind, slug string) string {
	return TaxonomyPrefix + locale + "/" + kind + "/" + slug
}
