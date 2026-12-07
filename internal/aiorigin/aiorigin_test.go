package aiorigin

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestParse(t *testing.T) {
	for raw, want := range map[string]string{
		"http://localhost:11434":         "http://127.0.0.1:11434",
		"http://127.0.0.1:11434/":        "http://127.0.0.1:11434",
		"http://192.168.100.100:11434":   "http://192.168.100.100:11434",
		"http://10.20.0.81:11434":        "http://10.20.0.81:11434",
		"http://172.16.4.2":              "http://172.16.4.2",
		"http://[fd00::1]:11434":         "http://[fd00::1]:11434",
		"http://ollama:11434":            "http://ollama:11434",
		"http://Ollama:11434":            "http://Ollama:11434",
		"https://llm.example.com":        "https://llm.example.com",
		"https://203.0.113.9:8443":       "https://203.0.113.9:8443",
		"http://[::ffff:192.168.1.2]:80": "http://[::ffff:192.168.1.2]:80",
	} {
		u, err := Parse(raw, "test")
		if err != nil || u.String() != want {
			t.Errorf("Parse(%q) = %v, %v; want %s", raw, u, err, want)
		}
	}
	for _, raw := range []string{
		"http://example.com", "http://llm.example.com:11434", "http://8.8.8.8:11434", "http://[2001:db8::1]",
		"http://[::ffff:192.0.2.1]", "http://169.254.1.1", "http://ollama.lan", "ftp://ollama",
		"http://127.0.0.1/path", "http://user:secret@ollama", "http://ollama?x=1", "http://ollama#x",
		"http://127.0.0.1:99999", "http://127.0.0.1:0", "http://", "ollama:11434", "http://-ollama",
	} {
		if u, err := Parse(raw, "test"); err == nil {
			t.Errorf("Parse(%q) accepted %s", raw, u)
		}
	}
}

func TestDialerRefusesPublicPlainHTTP(t *testing.T) {
	plain, _ := url.Parse("http://ollama:11434")
	dialer := Dialer(plain, time.Second)
	if err := dialer.Control("tcp", "203.0.113.9:11434", nil); err == nil {
		t.Fatal("a public address passed the plain HTTP check")
	}
	for _, address := range []string{"127.0.0.1:11434", "192.168.100.100:11434", "[fd12::5]:11434"} {
		if err := dialer.Control("tcp", address, nil); err != nil {
			t.Fatalf("%s: %v", address, err)
		}
	}
	secure, _ := url.Parse("https://llm.example.com")
	if Dialer(secure, time.Second).Control != nil {
		t.Fatal("an HTTPS origin was limited to the private network")
	}
}

func TestKey(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "key")
	if err := os.WriteFile(file, []byte("llmk_example\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	key, err := ReadKey(file)
	if err != nil || key != "llmk_example" {
		t.Fatalf("ReadKey = %q, %v", key, err)
	}
	if key, err := ReadKey(""); err != nil || key != "" {
		t.Fatal("an empty path must mean no key")
	}
	if err := os.WriteFile(file, []byte("two words"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadKey(file); err == nil {
		t.Fatal("a key with a space was accepted")
	}
	var seen string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { seen = r.Header.Get("Authorization") }))
	defer server.Close()
	client := &http.Client{Transport: WithKey(http.DefaultTransport, "llmk_example")}
	response, err := client.Get(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if seen != "Bearer llmk_example" {
		t.Fatalf("Authorization = %q", seen)
	}
	if WithKey(http.DefaultTransport, "") != http.DefaultTransport {
		t.Fatal("an empty key must leave the transport unchanged")
	}
}
