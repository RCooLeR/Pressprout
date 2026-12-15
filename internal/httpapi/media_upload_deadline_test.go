package httpapi

import (
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

type slowBody struct{ chunks int }

func (b *slowBody) Read(p []byte) (int, error) {
	if b.chunks == 0 {
		return 0, io.EOF
	}
	b.chunks--
	time.Sleep(100 * time.Millisecond)
	return copy(p, "part of a long film"), nil
}

// An upload may take longer than the server allows an ordinary request, as
// long as its bytes keep arriving.
func TestUploadReaderOutlivesReadTimeout(t *testing.T) {
	received := make(chan error, 1)
	upload := func(wrap bool) error {
		server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			var body io.Reader = r.Body
			if wrap {
				body = uploadReader{Reader: r.Body, controller: http.NewResponseController(w)}
			}
			_, err := io.Copy(io.Discard, body)
			received <- err
		}))
		server.Config.ReadTimeout = 300 * time.Millisecond
		server.Start()
		defer server.Close()
		if response, err := http.Post(server.URL, "application/octet-stream", &slowBody{chunks: 8}); err == nil {
			response.Body.Close()
		}
		return <-received
	}
	if err := upload(false); err == nil {
		t.Fatal("the fixture does not reach the read timeout")
	}
	if err := upload(true); err != nil {
		t.Fatal(err)
	}
}
