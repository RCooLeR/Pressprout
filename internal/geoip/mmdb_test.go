package geoip

import (
	"bytes"
	"encoding/binary"
	"net/netip"
	"os"
	"path/filepath"
	"testing"
)

// encodeMMDBString encodes an MMDB UTF-8 string (type 2).
func encodeMMDBString(b *bytes.Buffer, s string) {
	encodeCtrl(b, 2, len(s))
	b.WriteString(s)
}

func encodeMMDBUint16(b *bytes.Buffer, v uint16) {
	var raw [2]byte
	binary.BigEndian.PutUint16(raw[:], v)
	encodeCtrl(b, 5, 2)
	b.Write(raw[:])
}

func encodeMMDBUint32(b *bytes.Buffer, v uint32) {
	var raw [4]byte
	binary.BigEndian.PutUint32(raw[:], v)
	encodeCtrl(b, 6, 4)
	b.Write(raw[:])
}

func encodeCtrl(b *bytes.Buffer, typ byte, size int) {
	var ctrl byte
	if typ < 8 {
		ctrl = typ << 5
	}
	switch {
	case size < 29:
		b.WriteByte(ctrl | byte(size))
		if typ >= 8 {
			b.WriteByte(typ - 7)
		}
	default:
		b.WriteByte(ctrl | 29)
		if typ >= 8 {
			b.WriteByte(typ - 7)
		}
		b.WriteByte(byte(size - 29))
	}
}

func encodeMMDBMap(b *bytes.Buffer, pairs []struct {
	k string
	v func(*bytes.Buffer)
}) {
	encodeCtrl(b, 7, len(pairs))
	for _, p := range pairs {
		encodeMMDBString(b, p.k)
		p.v(b)
	}
}

func buildSyntheticCityMMDB(t *testing.T, countryISO, countryEN, countryUK, subISO, cityEN, cityUK string) []byte {
	t.Helper()
	// Build a minimal IPv4-only MMDB (record_size=24) with 1 node:
	// bit 0 (0.0.0.0/1) -> empty (nodeCount=1)
	// bit 1 (128.0.0.0/1, which covers 203.0.113.7) -> data offset 0 (record = nodeCount + 16 + 0 = 17)
	const nodeCount = 1
	var buf bytes.Buffer
	// Node 0: left = 1 (not found), right = 17 (data offset 0)
	buf.Write([]byte{0x00, 0x00, 0x01, 0x00, 0x00, 0x11})
	// 16-byte separator
	buf.Write(make([]byte, 16))
	// Data record at offset 0
	encodeMMDBMap(&buf, []struct {
		k string
		v func(*bytes.Buffer)
	}{
		{"country", func(w *bytes.Buffer) {
			encodeMMDBMap(w, []struct {
				k string
				v func(*bytes.Buffer)
			}{
				{"iso_code", func(w *bytes.Buffer) { encodeMMDBString(w, countryISO) }},
				{"names", func(w *bytes.Buffer) {
					encodeMMDBMap(w, []struct {
						k string
						v func(*bytes.Buffer)
					}{
						{"en", func(w *bytes.Buffer) { encodeMMDBString(w, countryEN) }},
						{"uk", func(w *bytes.Buffer) { encodeMMDBString(w, countryUK) }},
					})
				}},
			})
		}},
		{"subdivisions", func(w *bytes.Buffer) {
			encodeCtrl(w, 11, 1) // array of 1
			encodeMMDBMap(w, []struct {
				k string
				v func(*bytes.Buffer)
			}{
				{"iso_code", func(w *bytes.Buffer) { encodeMMDBString(w, subISO) }},
			})
		}},
		{"city", func(w *bytes.Buffer) {
			encodeMMDBMap(w, []struct {
				k string
				v func(*bytes.Buffer)
			}{
				{"names", func(w *bytes.Buffer) {
					encodeMMDBMap(w, []struct {
						k string
						v func(*bytes.Buffer)
					}{
						{"en", func(w *bytes.Buffer) { encodeMMDBString(w, cityEN) }},
						{"uk", func(w *bytes.Buffer) { encodeMMDBString(w, cityUK) }},
					})
				}},
			})
		}},
	})
	// Metadata marker + metadata map
	buf.Write(metadataMarker)
	encodeMMDBMap(&buf, []struct {
		k string
		v func(*bytes.Buffer)
	}{
		{"binary_format_major_version", func(w *bytes.Buffer) { encodeMMDBUint16(w, 2) }},
		{"binary_format_minor_version", func(w *bytes.Buffer) { encodeMMDBUint16(w, 0) }},
		{"ip_version", func(w *bytes.Buffer) { encodeMMDBUint16(w, 4) }},
		{"node_count", func(w *bytes.Buffer) { encodeMMDBUint32(w, nodeCount) }},
		{"record_size", func(w *bytes.Buffer) { encodeMMDBUint16(w, 24) }},
	})
	return buf.Bytes()
}

func TestMMDBCityLookupAndSpecialNetworks(t *testing.T) {
	path := filepath.Join(t.TempDir(), "GeoLite2-City.mmdb")
	if err := os.WriteFile(path, buildSyntheticCityMMDB(t, "UA", "Ukraine", "Україна", "30", "Kyiv", "Київ"), 0o600); err != nil {
		t.Fatal(err)
	}
	db, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	locEN := db.Lookup(netip.MustParseAddr("203.0.113.7"), "en")
	if locEN.CountryCode != "UA" || locEN.CountryName != "Ukraine" || locEN.Subdivision != "UA-30" || locEN.City != "Kyiv" {
		t.Fatalf("unexpected en lookup: %+v", locEN)
	}
	locUK := db.LookupString("203.0.113.7", "uk-UA")
	if locUK.CountryName != "Україна" || locUK.City != "Київ" {
		t.Fatalf("unexpected uk lookup: %+v", locUK)
	}
	if miss := db.LookupString("8.8.8.8", "en"); !miss.Empty() {
		t.Fatalf("expected miss for 0.0.0.0/1, got %+v", miss)
	}
	if priv := db.LookupString("172.18.0.2", "en"); priv.Network != "private" {
		t.Fatalf("expected private network, got %+v", priv)
	}
	if loop := db.LookupString("127.0.0.1", "en"); loop.Network != "loopback" {
		t.Fatalf("expected loopback network, got %+v", loop)
	}
	var nilDB *Database
	if priv := nilDB.LookupString("10.0.0.5", "en"); priv.Network != "private" {
		t.Fatalf("nil db should still classify private IP: %+v", priv)
	}
}
