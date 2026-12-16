package httpapi

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"image"
	"image/png"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync/atomic"
	"testing"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/builtinmodules"
	"github.com/RCooLeR/Pressprout/internal/imagegen"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func TestImageGenerationHTTPContract(t *testing.T) {
	ctx := t.Context()
	store := editorialAITestStore(t)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	site, daemon := uuid.New(), uuid.New()
	dir := t.TempDir()
	identity := access.New(store)
	login := func(name string, role access.Role) (string, uuid.UUID) {
		t.Helper()
		password := uuid.NewString()
		userID, err := identity.CreateUser(ctx, site, name, password, role, "", role == access.Admin)
		must(err)
		session, err := identity.SignIn(ctx, site, name, password)
		must(err)
		return session.Token, userID
	}
	operator, operatorID := login("image-operator", access.Admin)
	editor, _ := login("image-editor", access.Publisher)
	var pngBytes bytes.Buffer
	must(png.Encode(&pngBytes, image.NewGray(image.Rect(0, 0, 512, 512))))
	const privateMarker = "private scene at the window"
	pngBytes.WriteString(privateMarker)
	encoded := base64.StdEncoding.EncodeToString(pngBytes.Bytes())
	var submissions atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.Path {
		case "POST /sdcpp/v1/img_gen":
			if submissions.Add(1) == 2 {
				// An unreadable acknowledgement can hide an already accepted job.
				w.WriteHeader(202)
				_, _ = w.Write([]byte("{"))
				return
			}
			w.WriteHeader(202)
			_, _ = w.Write([]byte(`{"id":"job_integration","kind":"img_gen","status":"queued"}`))
		case "GET /sdcpp/v1/jobs/job_integration":
			_, _ = w.Write([]byte(`{"id":"job_integration","kind":"img_gen","status":"completed","result":{"output_format":"png","images":[{"index":0,"b64_json":"` + encoded + `"}]}}`))
		default:
			t.Errorf("unexpected image provider operation %s", r.Method)
			w.WriteHeader(404)
		}
	}))
	t.Cleanup(upstream.Close)
	newService := func() *imagegen.Service {
		t.Helper()
		local, err := imagegen.NewLocal(upstream.URL, `{"recipe":"sd-fixture","models":{"model":"checkpoints/fixture.safetensors"}}`)
		must(err)
		service, err := imagegen.NewService(store, site, daemon, dir, 3, local)
		must(err)
		return service
	}
	gen := newService()
	origin, _ := url.Parse("https://desk.example")
	public, _ := url.Parse("https://site.example")
	config := Config{SiteID: site, HostID: uuid.New(), Store: store, AdminOrigin: origin, PublicOrigin: public, PrivateFilesDir: dir}
	api, err := New(config)
	must(err)
	call := editorialAIRequest(t, &api, origin)
	const path = "/api/v1/media/image-generations"
	id := uuid.New()
	input := map[string]any{"request_id": id, "brief": privateMarker}
	call("POST", path, operator, "", input, 503)
	config.ImageGeneration = gen
	api, err = New(config)
	must(err)
	call("GET", path, "", "", nil, 401)
	call("POST", path, editor, "", input, 403)
	if !bytes.Contains(call("GET", "/api/v1/session", operator, "", nil, 200).Body.Bytes(), []byte(`"ai_image_generation":true`)) ||
		bytes.Contains(call("GET", "/api/v1/session", editor, "", nil, 200).Body.Bytes(), []byte("ai_image_generation")) {
		t.Fatal("generation flag does not match operator access")
	}
	read := func(res *httptest.ResponseRecorder) storage.ImageJob {
		t.Helper()
		var job storage.ImageJob
		must(json.Unmarshal(res.Body.Bytes(), &job))
		if bytes.Contains(res.Body.Bytes(), []byte(privateMarker)) || bytes.Contains(res.Body.Bytes(), []byte("job_integration")) {
			t.Fatal("private provider data in job receipt")
		}
		return job
	}
	job := read(call("POST", path, operator, "", input, 202))
	if job.ID != id || job.State != "queued" || job.VersionID != nil {
		t.Fatal("new job mismatch")
	}
	statusPath := path + "/" + id.String()
	_, err = store.SetModule(ctx, builtinmodules.ImageGeneration, false)
	must(err)
	blocked := uuid.New()
	// The route closes first. Check the shared service too, in case a request
	// already passed the route check when the module was disabled.
	call("POST", path, operator, "", map[string]any{"request_id": blocked, "brief": "Open form"}, 404)
	if _, _, err := gen.Create(ctx, operatorID, blocked, "Open form"); !errors.Is(err, storage.ErrImageGenerationDisabled) {
		t.Fatalf("new job after disabling generation: %v", err)
	}
	if _, err := store.ImageJob(ctx, site, blocked); !errors.Is(err, storage.ErrNotFound) {
		t.Fatalf("disabled generation left a new receipt: %v", err)
	}
	if replay, created, err := gen.Create(ctx, operatorID, id, privateMarker); err != nil || created || replay.ID != id {
		t.Fatalf("previous receipt was not replayable: %v", err)
	}
	_, err = store.SetModule(ctx, builtinmodules.ImageGeneration, true)
	must(err)
	call("POST", path, operator, "", input, 200)
	call("POST", path, operator, "", map[string]any{"request_id": id, "brief": "changed"}, 409)
	call("GET", statusPath, editor, "", nil, 403)
	must(gen.Step(ctx, uuid.New()))
	if read(call("GET", statusPath, operator, "", nil, 200)).State != "running" {
		t.Fatal("provider receipt was not persisted")
	}
	replacement := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		t.Error("replacement received a request for another recipe")
	}))
	defer replacement.Close()
	local, err := imagegen.NewLocal(replacement.URL, `{"recipe":"sd-fixture","models":{"model":"checkpoints/other.safetensors"}}`)
	must(err)
	config.ImageGeneration, err = imagegen.NewService(store, site, daemon, dir, 3, local)
	must(err)
	api, err = New(config)
	must(err)
	if !read(call("GET", statusPath, operator, "", nil, 200)).ProviderMismatch {
		t.Fatal("recipe mismatch not reported")
	}
	if err := config.ImageGeneration.Step(ctx, uuid.New()); err != storage.ErrNotFound {
		t.Fatalf("replacement worker claimed old job: %v", err)
	}
	config.ImageGeneration = gen
	api, err = New(config)
	must(err)
	// A new worker object picks up the recorded provider ID after a restart.
	gen = newService()
	must(gen.Step(ctx, uuid.New()))
	job = read(call("POST", path, operator, "", input, 200))
	if job.State != "completed" || job.VersionID == nil || submissions.Load() != 1 {
		t.Fatal("completion/replay did not reuse a single result")
	}
	source, err := store.FeaturedImageSource(ctx, site, *job.VersionID)
	must(err)
	if source.ContentType != "image/jpeg" {
		t.Fatal("generated image was not normalized")
	}
	private := call("GET", "/api/v1/media/versions/"+job.VersionID.String()+"/preview", operator, "", nil, 200)
	if private.Header().Get("Content-Type") != "image/jpeg" || bytes.Contains(private.Body.Bytes(), []byte(privateMarker)) {
		t.Fatal("private preview exposed source metadata")
	}
	list := call("GET", "/api/v1/media/files", operator, "", nil, 200)
	var files struct{ Items []storage.MediaVersion }
	must(json.Unmarshal(list.Body.Bytes(), &files))
	if len(files.Items) != 1 || files.Items[0].Editorial || files.Items[0].FeaturedRendition || files.Items[0].InlineRendition {
		t.Fatal("generated version was duplicated or shared")
	}
	unknown := uuid.New()
	second := map[string]any{"request_id": unknown, "brief": "Another image"}
	call("POST", path, operator, "", second, 202)
	must(gen.Step(ctx, uuid.New()))
	if read(call("POST", path, operator, "", second, 200)).State != "uncertain" {
		t.Fatal("ambiguous submission was retried or lost")
	}
	empty := map[string]any{}
	if read(call("POST", path+"/"+unknown.String()+"/cancel", operator, "", empty, 200)).State != "cancelled" {
		t.Fatal("operator abandonment did not persist")
	}
	third := uuid.New()
	call("POST", path, operator, "", map[string]any{"request_id": third, "brief": "Cancel before submission"}, 202)
	_, err = store.SetModule(ctx, builtinmodules.ImageGeneration, false)
	must(err)
	if canceled, err := store.CancelImageJob(ctx, site, operatorID, third); err != nil || canceled.State != "cancelled" {
		t.Fatalf("cancel queued job with module off: %v", err)
	}
	_, err = store.SetModule(ctx, builtinmodules.ImageGeneration, true)
	must(err)
	quota := call("POST", path, operator, "", map[string]any{"request_id": uuid.New(), "brief": "Fourth image"}, 429)
	if quota.Header().Get("Retry-After") == "" || submissions.Load() != 2 {
		t.Fatal("daily budget or submission count mismatch")
	}
	call("GET", path+"?limit=2", operator, "", nil, 200)
}
