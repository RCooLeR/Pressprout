package httpapi

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/builtinmodules"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

// TestDownloadsByGardenContract lets an account manage the downloads of its own
// garden, in the desk and as an agent. Those of other gardens do not exist for it.
func TestDownloadsByGardenContract(t *testing.T) {
	site := newAgentSite(t)
	_, err := site.store.SetModule(site.ctx, builtinmodules.Downloads, true)
	site.must(err)
	admin := site.administrator("downloads-admin")
	north, south := site.garden(admin, "north"), site.garden(admin, "south")
	site.role("reports", "downloads", "agents")
	person := site.person("downloads-north", grantIn("custom:reports", []uuid.UUID{north}))
	file := func(garden uuid.UUID, shared bool, name string) uuid.UUID {
		t.Helper()
		version, err := site.store.RegisterPrivateFileVersion(site.ctx, site.installed.SiteID, storage.PrivateFileVersion{GardenID: garden, AllGardens: shared, Checksum: strings.Repeat("a", 64), Size: 12, ContentType: "application/pdf", Name: name})
		site.must(err)
		return version.ID
	}
	own, foreign, shared := file(north, false, "north.pdf"), file(south, false, "south.pdf"), file(site.installed.HostID, true, "shared.pdf")
	const packages = "/api/v1/downloads/packages"
	create := func(who agentAccount, body map[string]any, status int) (uuid.UUID, string) {
		t.Helper()
		body["label"] = "Annual report"
		answer := site.desk(http.MethodPost, packages, who.token, "", body, status).Body
		var created struct {
			ID uuid.UUID `json:"package_id"`
		}
		if status == 201 {
			site.must(json.Unmarshal(answer.Bytes(), &created))
		}
		return created.ID, answer.String()
	}
	versions := func(ids ...uuid.UUID) map[string]any { return map[string]any{"version_ids": ids} }
	in := func(garden uuid.UUID, ids ...uuid.UUID) map[string]any {
		return map[string]any{"version_ids": ids, "garden_id": garden}
	}
	mine, _ := create(person, versions(own), 201)
	second, _ := create(person, in(north, shared), 201)
	create(person, versions(shared), 422) // It would belong to the main garden.
	create(person, versions(foreign), 422)
	create(person, in(south, shared), 422)
	if _, refused := create(person, in(north, foreign), 422); !strings.Contains(refused, "south.pdf") || !strings.Contains(refused, "another garden") {
		t.Fatalf("refusal: %s", refused)
	}
	theirs, _ := create(admin, versions(foreign), 201)
	everywhere, _ := create(admin, versions(shared), 201)

	list := func(who agentAccount, query string, want ...uuid.UUID) {
		t.Helper()
		var page storage.DownloadPackagePage
		site.must(json.Unmarshal(site.desk(http.MethodGet, packages+query, who.token, "", nil, 200).Body.Bytes(), &page))
		var counts storage.DownloadPackageCounts
		site.must(json.Unmarshal(site.desk(http.MethodGet, packages+"/counts"+query, who.token, "", nil, 200).Body.Bytes(), &counts))
		found := map[uuid.UUID]bool{}
		for _, item := range page.Items {
			found[item.PackageID] = true
		}
		if len(found) != len(want) || counts.All != int64(len(want)) {
			t.Fatalf("%d downloads and a count of %d, want %d", len(found), counts.All, len(want))
		}
		for _, id := range want {
			if !found[id] {
				t.Fatalf("%s is missing", id)
			}
		}
	}
	list(person, "", mine, second)
	list(admin, "", mine, second, theirs, everywhere)
	list(admin, "?garden_id="+south.String(), theirs)
	site.desk(http.MethodGet, packages+"?garden_id="+south.String(), person.token, "", nil, 404)

	grant, err := site.store.IssueDownloadGrant(site.ctx, site.installed.SiteID, theirs, foreign, strings.Repeat("b", 64), strings.Repeat("c", 64), time.Hour)
	site.must(err)
	for _, call := range []struct {
		method, path, version string
		body                  any
	}{
		{"GET", "", "", nil}, {"GET", "/grants", "", nil}, {"GET", "/password", "", nil}, {"GET", "/statistics", "", nil}, {"GET", "/statistics/daily", "", nil}, {"GET", "/terms", "", nil},
		{"POST", "/files", "", map[string]any{"version_id": shared}}, {"POST", "/revoke", "", nil}, {"POST", "/grants", "", map[string]any{"version_id": foreign, "idempotency_key": "k"}},
		{"PUT", "/password", `"0"`, map[string]any{"password": "a-long-enough-password"}}, {"PUT", "/terms", `"0"`, map[string]any{"text": "Terms"}},
		{"PUT", "/public", `"1"`, map[string]any{"version_id": foreign}}, {"PUT", "/label", `"1"`, map[string]any{"label": "Mine"}},
		{"PUT", "/limits", `"1"`, map[string]any{}}, {"POST", "/limits/impact", "", map[string]any{}},
		{"PUT", "/files/" + foreign.String() + "/notes", `"0"`, map[string]any{"notes": "Mine"}}, {"DELETE", "/files/" + foreign.String(), "", nil},
	} {
		if answer := site.desk(call.method, packages+"/"+theirs.String()+call.path, person.token, call.version, call.body, 404); strings.Contains(answer.Body.String(), "south.pdf") {
			t.Errorf("%s %s tells about the file: %s", call.method, call.path, answer.Body)
		}
	}
	site.desk(http.MethodPost, "/api/v1/downloads/grants/"+grant.ID.String()+"/revoke", person.token, "", nil, 404)
	if log := site.desk(http.MethodGet, "/api/v1/downloads/log", person.token, "", nil, 200).Body.String(); strings.Contains(log, theirs.String()) {
		t.Fatalf("the log shows another garden: %s", log)
	}
	if log := site.desk(http.MethodGet, "/api/v1/downloads/log.csv", person.token, "", nil, 200).Body.String(); strings.Contains(log, theirs.String()) {
		t.Fatalf("the export shows another garden: %s", log)
	}
	if log := site.desk(http.MethodGet, "/api/v1/downloads/log", admin.token, "", nil, 200).Body.String(); !strings.Contains(log, theirs.String()) {
		t.Fatalf("the administrator's log misses the grant: %s", log)
	}
	// The own garden's report can be replaced, with files of the garden and shared ones only.
	site.desk(http.MethodPost, packages+"/"+mine.String()+"/files", person.token, "", map[string]any{"version_id": shared}, 200)
	if refused := site.desk(http.MethodPost, packages+"/"+mine.String()+"/files", person.token, "", map[string]any{"version_id": foreign}, 422).Body.String(); !strings.Contains(refused, "another garden") {
		t.Fatal(refused)
	}
	site.desk(http.MethodPut, packages+"/"+mine.String()+"/terms", person.token, `"0"`, map[string]any{"text": "For readers of the north."}, 200)

	agent := person.connect("downloads")
	var page storage.DownloadPackagePage
	agent.call("list_download_packages", nil, &page)
	if len(page.Items) != 2 || page.Items[0].GardenID != north {
		t.Fatalf("the agent's list: %+v", page.Items)
	}
	agent.call("create_download_package", map[string]any{"label": "By an agent", "version_ids": []uuid.UUID{own}}, nil)
	agent.refused("create_download_package", map[string]any{"label": "Foreign", "version_ids": []uuid.UUID{foreign}}, "does not manage")
	agent.refused("get_download_package", map[string]any{"package_id": theirs}, "no such download")
	agent.refused("get_download_statistics", map[string]any{"package_id": theirs}, "no such download")
	agent.refused("add_download_file", map[string]any{"package_id": theirs, "version_id": shared}, "no such download")
	agent.refused("add_download_file", map[string]any{"package_id": mine, "version_id": foreign}, "another garden")
	agent.refused("set_public_download", map[string]any{"package_id": theirs, "version_id": foreign, "expected_revision": 1}, "no such download")

	// A role limited to one language or type manages no downloads, as before.
	partial := site.person("downloads-ja", grantIn("custom:reports", []uuid.UUID{north}, "ja"))
	site.desk(http.MethodGet, packages, partial.token, "", nil, 403)
	site.desk(http.MethodGet, packages+"/"+mine.String(), partial.token, "", nil, 403)
}
