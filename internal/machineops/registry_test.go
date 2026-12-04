package machineops

import "testing"

func TestSemanticTransitionPreservesMetadataAndReduction(t *testing.T) {
	old, err := New([]string{"article", "save", "history"})
	if err != nil {
		t.Fatal(err)
	}
	index := -1
	for i, definition := range definitions {
		if definition.ID == "article" {
			index = i
			break
		}
	}
	if index < 0 {
		t.Fatal("missing article operation")
	}
	previous := definitions[index].SemanticVersion
	definitions[index].SemanticVersion = 2
	defer func() { definitions[index].SemanticVersion = previous }()
	if old.Has("article") || !old.ContainsID("article") || old.Versions()["article"] != 1 {
		t.Fatal("old semantic authority was hidden or upgraded")
	}
	retained, err := old.Retain([]string{"article", "history"})
	if err != nil {
		t.Fatal(err)
	}
	if !retained.IsSubsetOf(old) || !retained.HasEntry(Entry{"article", 1}) || retained.Has("article") {
		t.Fatal("reduction escalated old semantic version")
	}
	newer, err := New([]string{"article"})
	if err != nil {
		t.Fatal(err)
	}
	if newer.IsSubsetOf(old) {
		t.Fatal("new semantic version became reduction")
	}
	if _, err := FromEntries([]Entry{{"article", 3}}); err == nil {
		t.Fatal("unknown semantic version accepted")
	}
}

func TestExactOperationSetsAndRequestSnapshots(t *testing.T) {
	old, err := New([]string{"article", "save", "history"})
	if err != nil {
		t.Fatal(err)
	}
	reports, err := Requested("admin:read")
	if err != nil {
		t.Fatal(err)
	}
	if old.Has("getAnalyticsSummary") || reports.Has("article") || reports.Has("setAnalyticsSettings") || reports.Has("exportAnalytics") || !reports.Has("getAnalyticsSummary") {
		t.Fatal("request preset broadened across effects/scope")
	}
	for _, ids := range [][]string{nil, {"*"}, {"getAnalyticsSummary", "getAnalyticsSummary"}, {"futureOperation"}} {
		if _, err := New(ids); err == nil {
			t.Fatal("unimplemented operation selection accepted")
		}
	}
	for _, entries := range [][]Entry{{{"article", 0}}, {{"article", 2}}, {{"getAnalyticsSummary", 2}}, {{"futureOperation", 1}}} {
		if _, err := FromEntries(entries); err == nil {
			t.Fatal("unknown operation/version accepted")
		}
	}
	read, _ := New([]string{"article"})
	if !read.IsSubsetOf(old) || old.IsSubsetOf(read) {
		t.Fatal("reduction changed authority")
	}
	entries := reports.Entries()
	entries[0].ID = "setAnalyticsSettings"
	if reports.Has("setAnalyticsSettings") {
		t.Fatal("request metadata mutated frozen set")
	}
	for _, scope := range []string{"admin:read admin:read", "admin:read article:full-read", "admin:*", ""} {
		if _, err := Requested(scope); err == nil {
			t.Fatal("unknown/mixed request accepted")
		}
	}
}

func TestGeneralSettingsExactAuthority(t *testing.T) {
	old, err := New([]string{"getDiscussionSettings", "setAnalyticsSettings"})
	if err != nil {
		t.Fatal(err)
	}
	if old.Has("getGeneralSettings") || old.Has("setGeneralSettings") {
		t.Fatal("existing exact permissions widened")
	}
	read, err := Requested("admin:read")
	if err != nil {
		t.Fatal(err)
	}
	if !read.Has("getGeneralSettings") || read.Has("setGeneralSettings") {
		t.Fatal("General read preset mixed effects")
	}
	write, err := Requested("admin:write")
	if err != nil {
		t.Fatal(err)
	}
	if write.Has("getGeneralSettings") || !write.Has("setGeneralSettings") {
		t.Fatal("General write preset mixed effects")
	}
	for _, route := range GeneralSettingsRoutes() {
		if GeneralSettingsOperation(route.Method, route.Pattern) != route.ID {
			t.Fatal("General exact binding missing")
		}
		if route.Method == "GET" && GeneralSettingsOperation("HEAD", route.Pattern) != route.ID {
			t.Fatal("General HEAD read binding missing")
		}
	}
	if GeneralSettingsOperation("POST", "PUT /api/v1/site/general") != "" || GeneralSettingsOperation("GET", "GET /api/v1/site/seo") != "" {
		t.Fatal("unreviewed General binding")
	}
}

func TestReadingSettingsExactAuthority(t *testing.T) {
	old, err := New([]string{"getGeneralSettings", "setGeneralSettings"})
	if err != nil {
		t.Fatal(err)
	}
	if old.Has("getReadingSettings") || old.Has("setReadingSettings") {
		t.Fatal("existing exact settings grants widened")
	}
	read, err := Requested("admin:read")
	if err != nil {
		t.Fatal(err)
	}
	write, err := Requested("admin:write")
	if err != nil {
		t.Fatal(err)
	}
	if !read.Has("getReadingSettings") || read.Has("setReadingSettings") || write.Has("getReadingSettings") || !write.Has("setReadingSettings") {
		t.Fatal("Reading read/write effects mixed")
	}
	for _, route := range ReadingSettingsRoutes() {
		if ReadingSettingsOperation(route.Method, route.Pattern) != route.ID {
			t.Fatal("Reading binding missing")
		}
	}
	if ReadingSettingsOperation("HEAD", "GET /api/v1/site/reading") != "getReadingSettings" || ReadingSettingsOperation("GET", "GET /api/v1/site/reading/targets") != "listReadingTargets" {
		t.Fatal("Reading exact route scope changed")
	}
}

func TestReadingTargetIndependentAuthority(t *testing.T) {
	old, err := New([]string{"getReadingSettings", "setReadingSettings"})
	if err != nil {
		t.Fatal(err)
	}
	if old.Has("listReadingTargets") {
		t.Fatal("existing Reading consent widened")
	}
	read, err := Requested("admin:read")
	if err != nil {
		t.Fatal(err)
	}
	write, err := Requested("admin:write")
	if err != nil {
		t.Fatal(err)
	}
	if !read.Has("listReadingTargets") || write.Has("listReadingTargets") {
		t.Fatal("target read preset mixed with write")
	}
	if ReadingSettingsOperation("HEAD", "GET /api/v1/site/reading/targets") != "listReadingTargets" || ReadingSettingsOperation("PUT", "GET /api/v1/site/reading/targets") != "" {
		t.Fatal("target exact route binding changed")
	}
}

func TestSearchSettingsExactAuthority(t *testing.T) {
	old, err := New([]string{"getReadingSettings", "setGeneralSettings"})
	if err != nil {
		t.Fatal(err)
	}
	if old.Has("getSearchSettings") || old.Has("setSearchSettings") {
		t.Fatal("existing settings consent widened")
	}
	read, err := Requested("admin:read")
	if err != nil {
		t.Fatal(err)
	}
	write, err := Requested("admin:write")
	if err != nil {
		t.Fatal(err)
	}
	if !read.Has("getSearchSettings") || read.Has("setSearchSettings") || write.Has("getSearchSettings") || !write.Has("setSearchSettings") {
		t.Fatal("Search effects mixed")
	}
	for _, route := range SearchSettingsRoutes() {
		if SearchSettingsOperation(route.Method, route.Pattern) != route.ID {
			t.Fatal("Search exact route missing")
		}
	}
	if SearchSettingsOperation("HEAD", "GET /api/v1/site/search") != "getSearchSettings" || SearchSettingsOperation("GET", "GET /api/v1/site/search/other") != "" || SearchSettingsOperation("POST", "PUT /api/v1/site/search") != "" {
		t.Fatal("Search route scope changed")
	}
}

func TestContentCollectionAuthorityIsIndependent(t *testing.T) {
	old, err := New([]string{"article", "save", "history"})
	if err != nil {
		t.Fatal(err)
	}
	if old.Has("listArticles") || old.Has("listArticleFilters") {
		t.Fatal("selected-article policy widened to collection discovery")
	}
	for _, route := range ContentCollectionRoutes() {
		if ContentCollectionOperation(route.Method, route.Pattern) != route.ID {
			t.Fatal("collection exact route binding missing")
		}
	}
	reads, err := Requested("admin:read")
	if err != nil {
		t.Fatal(err)
	}
	writes, err := Requested("admin:write")
	if err != nil {
		t.Fatal(err)
	}
	if !reads.Has("listArticles") || !reads.Has("listArticleFilters") || writes.Has("listArticles") {
		t.Fatal("collection read choices mixed with writes")
	}
	if ContentCollectionOperation("POST", "GET /api/v1/content") != "" {
		t.Fatal("collection permission grants creation")
	}
}
