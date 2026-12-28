package pages

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestTransportStaysInTheProcess(t *testing.T) {
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Host != "public.example" || r.URL.Host != "" || r.RequestURI != "/a%20b?q=1" || r.URL.Path != "/a b" || !IsRaw(r.Context()) {
			t.Errorf("wrong server request: %s %s %s", r.Host, r.RequestURI, r.URL)
		}
		body, err := io.ReadAll(r.Body)
		if err != nil || string(body) != "sent" {
			t.Errorf("body = %q, %v", body, err)
		}
		w.Header().Set("X-Test", "before")
		w.WriteHeader(http.StatusTeapot)
		w.Header().Set("X-Test", "after")
		_, _ = io.WriteString(w, "answer")
	})
	client := &http.Client{Transport: Transport(handler)}
	request, err := http.NewRequestWithContext(Raw(t.Context()), http.MethodPost, "https://public.example/a%20b?q=1", strings.NewReader("sent"))
	if err != nil {
		t.Fatal(err)
	}
	response, err := client.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	body, _ := io.ReadAll(response.Body)
	if response.StatusCode != http.StatusTeapot || response.Header.Get("X-Test") != "before" || string(body) != "answer" || request.URL.Host != "public.example" {
		t.Fatalf("answer = %d %v %q", response.StatusCode, response.Header, body)
	}
}

func TestTransportEmptyAnswerAndCancellation(t *testing.T) {
	client := &http.Client{Transport: Transport(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))}
	response, err := client.Get("https://public.example/")
	if err != nil || response.StatusCode != http.StatusOK || response.ContentLength != 0 {
		t.Fatalf("empty answer = %v, %v", response, err)
	}
	response.Body.Close()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	request, _ := http.NewRequestWithContext(ctx, http.MethodGet, "https://public.example/", nil)
	if _, err := client.Do(request); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled request = %v", err)
	}
	if IsRaw(ctx) {
		t.Fatal("an ordinary request counts as raw")
	}
}
