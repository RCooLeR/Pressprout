package access

import "testing"

func TestClientAddressNormalizesIPv6To64(t *testing.T) {
	a := clientAddress("[2001:db8:abcd:1234::1]:54321")
	b := clientAddress("2001:db8:abcd:1234:ffff:ffff:ffff:ffff")
	c := clientAddress("2001:db8:abcd:1235::1")
	if a != "2001:db8:abcd:1234::/64" || a != b {
		t.Fatalf("expected IPv6 addresses in same /64 to match: a=%q b=%q", a, b)
	}
	if a == c {
		t.Fatalf("expected distinct IPv6 /64 prefixes to differ: a=%q c=%q", a, c)
	}
	if got := clientAddress("198.51.100.7:443"); got != "198.51.100.7" {
		t.Fatalf("expected exact IPv4 address, got %q", got)
	}
}
