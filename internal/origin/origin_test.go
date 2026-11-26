package origin

import "testing"

func TestNetworkOrigin(t *testing.T) {
	for _, tc := range []struct{ raw, want string }{
		{"https://PRESS.Example.:00443", "https://press.example"},
		{"https://press.example:444", "https://press.example:444"},
		{"http://127.0.0.1:080", "http://127.0.0.1"},
		{"http://LOCALHOST:8080", "http://localhost:8080"},
		{"http://[0:0::1]:8080", "http://[::1]:8080"},
		{"http://[::ffff:127.0.0.1]", "http://127.0.0.1"},
		{"http://press.example", ""},
		{"http://localhost.press.example", ""},
		{"https://127.1", ""},
		{"https://0x7f000001", ""},
		{"https://press.example/", ""},
		{"https://press.example/path", ""},
		{"https://press.example?x=", ""},
		{"https://press.example#", ""},
		{"https://user@press.example", ""},
		{"https://*.press.example", ""},
	} {
		t.Run(tc.raw, func(t *testing.T) {
			got, err := Network(tc.raw)
			if got != tc.want || (tc.want == "") != (err != nil) {
				t.Fatalf("got %q, %v; want %q", got, err, tc.want)
			}
		})
	}
}
