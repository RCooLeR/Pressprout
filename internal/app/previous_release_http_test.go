package app

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"pressprout/internal/forms"
	"pressprout/internal/storage"
)

// Run in a subtest so the retained CLI releases its listener and database pool
// before the migration starts. Use only the child process's ordinary HTTP API.
func releaseDesk(t *testing.T, binary string, engine storage.Engine, credential string, host uuid.UUID, session string, flags ...string) func(method, host, path, body, tag, bearer string, want int) (http.Header, []byte) {
	t.Helper()
	const listener = "127.0.0.1:9183"
	const deskOrigin = "https://desk.example"
	const publicOrigin = "https://public.example"
	ctx, stop := context.WithCancel(t.Context())
	args := []string{
		"--engine", string(engine), "--dsn-file", credential, "serve",
		"--site-id", demoType.SiteID.String(), "--host-id", host.String(),
		"--listen", listener, "--ops-listen", "127.0.0.1:0",
		"--admin-origin", deskOrigin, "--public-origin", publicOrigin,
	}
	args = append(args, flags...)
	process, err := startUpgradeCLI(ctx, binary, args, nil)
	if err != nil {
		stop()
		t.Fatal("could not start the release CLI")
	}
	exited := make(chan error, 1)
	go func() { exited <- process.Wait(); close(exited) }()
	cleanup := func() { stop(); <-exited }
	client := &http.Client{
		Transport: &http.Transport{},
		Timeout:   2 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	t.Cleanup(func() { client.CloseIdleConnections(); cleanup() })
	call := func(method, deskHost, path, patch, tag, bearer string) (*http.Response, error) {
		req, err := http.NewRequestWithContext(ctx, method, "http://"+listener+path, strings.NewReader(patch))
		if err != nil {
			return nil, err
		}
		req.Host = deskHost
		if bearer != "" {
			req.Header.Set("Authorization", "Bearer "+bearer)
		} else if deskHost == "desk.example" && session != "" {
			req.AddCookie(&http.Cookie{Name: "__Host-pressprout", Value: session})
		}
		if patch != "" {
			if deskHost == "public.example" && strings.HasPrefix(path, forms.PathPrefix) {
				req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
				req.Header.Set("Origin", publicOrigin)
			} else {
				req.Header.Set("Content-Type", "application/json")
			}
			if deskHost == "desk.example" && bearer == "" {
				req.Header.Set("Origin", deskOrigin)
			}
			if tag != "" {
				req.Header.Set("If-Match", tag)
			}
		}
		return client.Do(req)
	}
	wantStatus := http.StatusOK
	if session == "" {
		wantStatus = http.StatusUnauthorized
	}
	deadline := time.Now().Add(10 * time.Second)
	for {
		reply, err := call(http.MethodGet, "desk.example", "/api/v1/session", "", "", "")
		if err == nil {
			reply.Body.Close()
			if reply.StatusCode != wantStatus {
				t.Fatalf("release session endpoint returned HTTP %d, want %d", reply.StatusCode, wantStatus)
			}
			break
		}
		select {
		case <-exited:
			t.Fatal("release exited before serving the rehearsal")
		case <-time.After(25 * time.Millisecond):
		}
		if time.Now().After(deadline) {
			t.Fatal("release did not start serving the rehearsal")
		}
	}
	return func(method, host, path, patch, tag, bearer string, want int) (http.Header, []byte) {
		t.Helper()
		resp, err := call(method, host, path, patch, tag, bearer)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != want {
			if strings.HasPrefix(path, "/preview/") {
				path = "/preview/[redacted]"
			}
			t.Fatalf("%s %s returned HTTP %d", method, path, resp.StatusCode)
		}
		raw, err := io.ReadAll(resp.Body)
		if err != nil {
			t.Fatal(err)
		}
		return resp.Header, raw
	}
}
