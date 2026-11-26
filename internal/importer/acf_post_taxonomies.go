package importer

import (
	"cmp"
	"errors"
	"net/url"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

type postTaxonomyFilter map[string]map[string]bool

func acfPostTaxonomies(field acfField) (postTaxonomyFilter, error) {
	if len(field.Taxonomy) > 128<<10 {
		return nil, errors.New("ACF taxonomy filter exceeds the size limit")
	}
	values, err := acfPostFilterValues(field.Taxonomy)
	if err != nil || len(values) == 0 {
		return nil, err
	}
	groups := make(postTaxonomyFilter)
	for _, value := range values {
		domain, raw, found := strings.Cut(value, ":")
		slug := normalizedWXRTermSlug(raw)
		if !found || !mappingKey.MatchString(domain) || slug == "" {
			return nil, errors.New("invalid ACF taxonomy filter value")
		}
		if groups[domain] == nil {
			groups[domain] = make(map[string]bool)
		}
		groups[domain][slug] = true
	}
	return groups, nil
}

// WordPress exports normally use percent-encoded UTF-8 slugs. The same
// identity may appear as literal UTF-8 in a saved ACF field definition.
func normalizedWXRTermSlug(raw string) string {
	if raw == "" || len(raw) > 1024 {
		return ""
	}
	slug, err := url.PathUnescape(raw)
	if err != nil || !utf8.ValidString(slug) {
		return ""
	}
	for _, r := range slug {
		if r < utf8.RuneSelf {
			if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_' || r == '.') {
				return ""
			}
		} else if !unicode.IsGraphic(r) || unicode.IsSpace(r) {
			return ""
		}
	}
	return slug
}

type wxrTermKey struct{ domain, slug string }

type postTaxonomyTerm struct {
	id      int64
	parent  string
	invalid bool
	depth   int
	start   int
	end     int
	child   *postTaxonomyTerm
	sibling *postTaxonomyTerm
}

const (
	maxPostTaxonomyTerms = 1024
	maxTermAncestryDepth = 128
)

type postTaxonomyEvidence struct {
	domains   map[string]bool
	terms     map[wxrTermKey]*postTaxonomyTerm
	ids       map[int64]wxrTermKey
	assigned  map[int64]postTaxonomyAssignments
	ambiguous bool
}

type postTaxonomyAssignments struct {
	direct []wxrTermKey
	ranks  []int
}

func (e *postTaxonomyEvidence) addDefinition(term wxrTermDefinition) error {
	if term.AmbiguousIdentity {
		e.ambiguous = true
	}
	key := wxrTermKey{term.Domain, normalizedWXRTermSlug(term.Slug)}
	if key.slug == "" || !mappingKey.MatchString(key.domain) {
		return nil
	}
	parent := normalizedWXRTermSlug(term.Parent)
	value := &postTaxonomyTerm{id: term.ID, parent: parent, invalid: term.Invalid || (term.Parent != "" && parent == "")}
	// Observe IDs even in unselected taxonomies because WordPress term IDs
	// identify a unique source term across taxonomies.
	if term.ID > 0 {
		if prior, exists := e.ids[term.ID]; exists && prior != key {
			value.invalid = true
			if previous, selected := e.terms[prior]; selected {
				previous.invalid = true
			}
		} else {
			e.ids[term.ID] = key
		}
	}
	if e.domains[key.domain] {
		if prior := e.terms[key]; prior != nil {
			value.invalid = value.invalid || prior.invalid || prior.id != value.id || prior.parent != value.parent
		}
		e.terms[key] = value
	}
	return nil
}

func (e *postTaxonomyEvidence) addAssignments(id int64, terms []term) {
	var assigned []wxrTermKey
	for _, term := range terms {
		if term.Untrusted || !e.domains[term.Domain] {
			continue
		}
		if slug := normalizedWXRTermSlug(term.Key); slug != "" {
			if len(assigned) == maxPostTaxonomyTerms {
				return
			}
			assigned = append(assigned, wxrTermKey{term.Domain, slug})
		}
	}
	if len(assigned) > 0 {
		e.assigned[id] = postTaxonomyAssignments{direct: assigned}
	}
}

func (e *postTaxonomyEvidence) finalize() {
	if e.ambiguous {
		e.terms, e.ids, e.assigned = nil, nil, nil
		return
	}
	// Each definition has at most one parent. Walk each unvisited chain
	// once, then unwind it to assign depth and link valid descendants.
	var roots, path []*postTaxonomyTerm
	for key, definition := range e.terms {
		path = path[:0]
		for node := definition; node != nil && node.depth == 0; node = e.terms[wxrTermKey{key.domain, node.parent}] {
			node.depth = -1
			path = append(path, node)
		}
		for i := len(path) - 1; i >= 0; i-- {
			node := path[i]
			parent := e.terms[wxrTermKey{key.domain, node.parent}]
			switch {
			case node.invalid || parent != nil && (parent.depth < 1 || parent.invalid || parent.depth >= maxTermAncestryDepth):
				node.invalid = true
			case parent == nil:
				node.depth = 1
				roots = append(roots, node)
			default:
				node.depth = parent.depth + 1
				node.sibling, parent.child = parent.child, node
			}
		}
	}

	// A term is a descendant exactly when its preorder rank falls in
	// its ancestor's half-open interval. Depth is bounded above.
	rank := 0
	var visit func(*postTaxonomyTerm)
	visit = func(node *postTaxonomyTerm) {
		node.start = rank
		rank++
		for child := node.child; child != nil; child = child.sibling {
			visit(child)
		}
		node.end = rank
	}
	for _, root := range roots {
		visit(root)
	}

	for id, assigned := range e.assigned {
		kept := assigned.direct[:0]
		for _, key := range assigned.direct {
			if node := e.terms[key]; node == nil {
				// A scoped export may prove direct membership without a
				// channel definition for this term.
				kept = append(kept, key)
			} else if !node.invalid {
				assigned.ranks = append(assigned.ranks, node.start)
			}
		}
		clear(assigned.direct[len(kept):])
		slices.SortFunc(kept, compareWXRTermKeys)
		assigned.direct = slices.Compact(kept)
		slices.Sort(assigned.ranks)
		assigned.ranks = slices.Compact(assigned.ranks)
		e.assigned[id] = assigned
	}
	e.ids = nil
}

func compareWXRTermKeys(a, b wxrTermKey) int {
	if c := cmp.Compare(a.domain, b.domain); c != 0 {
		return c
	}
	return cmp.Compare(a.slug, b.slug)
}

func (e *postTaxonomyEvidence) matches(id int64, groups postTaxonomyFilter, anyGroup bool) bool {
	if e == nil || e.ambiguous {
		return false
	}
	assigned, ok := e.assigned[id]
	if !ok {
		return false
	}
	for domain, slugs := range groups {
		matched := false
		for slug := range slugs {
			key := wxrTermKey{domain, slug}
			if node := e.terms[key]; node == nil {
				_, matched = slices.BinarySearchFunc(assigned.direct, key, compareWXRTermKeys)
			} else if !node.invalid {
				at, _ := slices.BinarySearch(assigned.ranks, node.start)
				matched = at < len(assigned.ranks) && assigned.ranks[at] < node.end
			}
			if matched {
				break
			}
		}
		if matched == anyGroup {
			return anyGroup
		}
	}
	return !anyGroup
}
