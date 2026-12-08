// Package geoip provides offline, zero-dependency IP geolocation lookups
// against MaxMind GeoLite2-City / GeoIP2-City / DB-IP City MMDB v2 files.
package geoip

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"net/netip"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// Location is the resolved geographic metadata for an IP address.
type Location struct {
	CountryCode string `json:"country_code,omitempty"`
	CountryName string `json:"country_name,omitempty"`
	Subdivision string `json:"subdivision,omitempty"`
	City        string `json:"city,omitempty"`
	Network     string `json:"network,omitempty"`
}

// Empty reports whether no geographic or special-network metadata was found.
func (l Location) Empty() bool {
	return l.CountryCode == "" && l.CountryName == "" && l.Subdivision == "" && l.City == "" && l.Network == ""
}

// Database holds a hot-reloadable MaxMind DB v2 City database.
type Database struct {
	path      string
	checkRate time.Duration

	current atomic.Pointer[mmdb]

	mu      sync.Mutex
	modTime time.Time
	size    int64
	checked time.Time
}

const (
	maxMMDBBytes      = 256 << 20 // 256 MiB safety cap for local City databases.
	defaultCheckEvery = time.Minute
	dataSepBytes      = 16
)

var metadataMarker = []byte("\xab\xcd\xefMaxMind.com")

// Open loads a local MMDB v2 file from path. If path is empty, Open returns (nil, nil).
func Open(path string) (*Database, error) {
	if strings.TrimSpace(path) == "" {
		return nil, nil
	}
	db := &Database{path: path, checkRate: defaultCheckEvery}
	if err := db.reload(true); err != nil {
		return nil, err
	}
	return db, nil
}

// NewDatabase is Open for a file an Updater maintains: a missing or unreadable file leaves the
// database empty, and lookups return nothing until a valid file is installed and reloaded.
func NewDatabase(path string) *Database {
	if strings.TrimSpace(path) == "" {
		return nil
	}
	db := &Database{path: path, checkRate: defaultCheckEvery}
	_ = db.reload(true)
	return db
}

// Reload reads the file again even when its size and modification time look unchanged.
func (d *Database) Reload() error {
	if d == nil {
		return errors.New("no geoip database configured")
	}
	return d.reload(true)
}

// Info describes the loaded file; Loaded is false while no valid file has been read.
type Info struct {
	Loaded       bool       `json:"loaded"`
	DatabaseType string     `json:"database_type,omitempty"`
	BuiltAt      *time.Time `json:"built_at,omitempty"`
}

// Info reports the metadata of the loaded file.
func (d *Database) Info() Info {
	if d == nil {
		return Info{}
	}
	reader := d.current.Load()
	if reader == nil {
		return Info{}
	}
	info := Info{Loaded: true, DatabaseType: reader.databaseType}
	if reader.buildEpoch > 0 && reader.buildEpoch < math.MaxInt64 {
		built := time.Unix(int64(reader.buildEpoch), 0).UTC()
		info.BuiltAt = &built
	}
	return info
}

// Path returns the configured database file path.
func (d *Database) Path() string {
	if d == nil {
		return ""
	}
	return d.path
}

// Lookup resolves addr using the loaded MMDB file and optional preferred locale
// (such as "uk" or "en"). Private and loopback addresses return a network label
// even when no MMDB database is configured.
func (d *Database) Lookup(addr netip.Addr, locale string) Location {
	if !addr.IsValid() {
		return Location{}
	}
	addr = addr.Unmap()
	if addr.IsLoopback() {
		return Location{Network: "loopback"}
	}
	if addr.IsPrivate() || addr.IsLinkLocalUnicast() {
		return Location{Network: "private"}
	}
	if d == nil {
		return Location{}
	}
	d.maybeReload()
	reader := d.current.Load()
	if reader == nil {
		return Location{}
	}
	return reader.lookup(addr, locale)
}

// LookupString parses raw as an IP address and calls Lookup.
func (d *Database) LookupString(raw, locale string) Location {
	addr, err := netip.ParseAddr(strings.TrimSpace(raw))
	if err != nil {
		return Location{}
	}
	return d.Lookup(addr, locale)
}

func (d *Database) maybeReload() {
	now := time.Now()
	d.mu.Lock()
	if now.Sub(d.checked) < d.checkRate {
		d.mu.Unlock()
		return
	}
	d.checked = now
	d.mu.Unlock()
	_ = d.reload(false)
}

func (d *Database) reload(force bool) error {
	info, err := os.Stat(d.path)
	if err != nil {
		return fmt.Errorf("stat geoip database: %w", err)
	}
	if !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() > maxMMDBBytes {
		return errors.New("geoip database must be a non-empty regular file up to 256 MiB")
	}
	d.mu.Lock()
	unchanged := !force && info.ModTime().Equal(d.modTime) && info.Size() == d.size
	d.mu.Unlock()
	if unchanged {
		return nil
	}
	raw, err := os.ReadFile(d.path)
	if err != nil {
		return fmt.Errorf("read geoip database: %w", err)
	}
	parsed, err := parseMMDB(raw)
	if err != nil {
		return fmt.Errorf("parse geoip database: %w", err)
	}
	d.mu.Lock()
	d.modTime, d.size, d.checked = info.ModTime(), info.Size(), time.Now()
	d.mu.Unlock()
	d.current.Store(parsed)
	return nil
}

type mmdb struct {
	buf             []byte
	nodeCount       uint32
	recordSize      uint16
	ipVersion       uint16
	nodeByteSize    uint32
	searchTreeSize  uint32
	dataSectionOff  uint32
	ipv4StartNode   uint32
	databaseType    string
	buildEpoch      uint64
}

func parseMMDB(data []byte) (*mmdb, error) {
	// Metadata sits within the final 128 KiB of the file per MMDB v2 spec.
	searchStart := max(0, len(data)-128*1024)
	idx := bytes.LastIndex(data[searchStart:], metadataMarker)
	if idx < 0 {
		return nil, errors.New("missing MaxMind DB metadata marker")
	}
	metaOff := searchStart + idx + len(metadataMarker)
	metaVal, _, err := decodeValue(data[metaOff:], 0, 0)
	if err != nil {
		return nil, fmt.Errorf("invalid metadata: %w", err)
	}
	meta, ok := metaVal.(map[string]any)
	if !ok {
		return nil, errors.New("metadata is not a map")
	}
	major := asUint(meta["binary_format_major_version"])
	if major != 2 {
		return nil, fmt.Errorf("unsupported MMDB major version %d", major)
	}
	nodeCount := uint32(asUint(meta["node_count"]))
	recordSize := uint16(asUint(meta["record_size"]))
	ipVersion := uint16(asUint(meta["ip_version"]))
	if nodeCount == 0 || (recordSize != 24 && recordSize != 28 && recordSize != 32) || (ipVersion != 4 && ipVersion != 6) {
		return nil, errors.New("invalid MMDB tree geometry")
	}
	nodeByteSize := uint32(recordSize) / 4 // 2 records per node: 6, 7, or 8 bytes.
	searchTreeSize := nodeCount * nodeByteSize
	dataSectionOff := searchTreeSize + dataSepBytes
	if int(dataSectionOff) > metaOff {
		return nil, errors.New("MMDB search tree exceeds file size")
	}
	r := &mmdb{
		buf:            data,
		nodeCount:      nodeCount,
		recordSize:     recordSize,
		ipVersion:      ipVersion,
		nodeByteSize:   nodeByteSize,
		searchTreeSize: searchTreeSize,
		dataSectionOff: dataSectionOff,
		buildEpoch:     asUint(meta["build_epoch"]),
	}
	if kind, ok := meta["database_type"].(string); ok && len(kind) <= 64 {
		r.databaseType = kind
	}
	if ipVersion == 6 {
		// Walk 96 zero bits to find the IPv4 subtree root (::/96).
		node := uint32(0)
		for range 96 {
			if node >= nodeCount {
				break
			}
			node = r.readRecord(node, 0)
		}
		r.ipv4StartNode = node
	}
	return r, nil
}

func (r *mmdb) lookup(addr netip.Addr, locale string) Location {
	addr = addr.Unmap()
	var bytesIP []byte
	node := uint32(0)
	if addr.Is4() {
		v4 := addr.As4()
		bytesIP = v4[:]
		if r.ipVersion == 6 {
			node = r.ipv4StartNode
		}
	} else {
		if r.ipVersion == 4 {
			return Location{}
		}
		v6 := addr.As16()
		bytesIP = v6[:]
	}
	for _, b := range bytesIP {
		for bit := 7; bit >= 0; bit-- {
			if node >= r.nodeCount {
				break
			}
			dir := (b >> uint(bit)) & 1
			node = r.readRecord(node, dir)
		}
		if node >= r.nodeCount {
			break
		}
	}
	if node == r.nodeCount || node < r.nodeCount {
		return Location{}
	}
	resolved := (node - r.nodeCount) - dataSepBytes
	dataSection := r.buf[r.dataSectionOff:]
	if int(resolved) >= len(dataSection) {
		return Location{}
	}
	val, _, err := decodeValue(dataSection, int(resolved), 0)
	if err != nil {
		return Location{}
	}
	record, ok := val.(map[string]any)
	if !ok {
		return Location{}
	}
	return extractLocation(record, locale)
}

func (r *mmdb) readRecord(node uint32, bit byte) uint32 {
	off := node * r.nodeByteSize
	switch r.recordSize {
	case 24:
		if bit == 1 {
			off += 3
		}
		return uint32(r.buf[off])<<16 | uint32(r.buf[off+1])<<8 | uint32(r.buf[off+2])
	case 28:
		mid := r.buf[off+3]
		if bit == 0 {
			return uint32(mid&0xF0)<<20 | uint32(r.buf[off])<<16 | uint32(r.buf[off+1])<<8 | uint32(r.buf[off+2])
		}
		return uint32(mid&0x0F)<<24 | uint32(r.buf[off+4])<<16 | uint32(r.buf[off+5])<<8 | uint32(r.buf[off+6])
	case 32:
		if bit == 1 {
			off += 4
		}
		return binary.BigEndian.Uint32(r.buf[off : off+4])
	default:
		return r.nodeCount
	}
}

func extractLocation(record map[string]any, locale string) Location {
	var loc Location
	if country, ok := record["country"].(map[string]any); ok {
		loc.CountryCode, _ = country["iso_code"].(string)
		loc.CountryName = pickLocalizedName(country["names"], locale)
	} else if reg, ok := record["registered_country"].(map[string]any); ok {
		loc.CountryCode, _ = reg["iso_code"].(string)
		loc.CountryName = pickLocalizedName(reg["names"], locale)
	}
	if subs, ok := record["subdivisions"].([]any); ok && len(subs) > 0 {
		if first, ok := subs[0].(map[string]any); ok {
			if iso, _ := first["iso_code"].(string); iso != "" && loc.CountryCode != "" {
				loc.Subdivision = loc.CountryCode + "-" + iso
			} else {
				loc.Subdivision = pickLocalizedName(first["names"], locale)
			}
		}
	}
	if city, ok := record["city"].(map[string]any); ok {
		loc.City = pickLocalizedName(city["names"], locale)
	}
	return loc
}

func pickLocalizedName(raw any, locale string) string {
	names, ok := raw.(map[string]any)
	if !ok {
		return ""
	}
	if locale != "" {
		if s, ok := names[locale].(string); ok && s != "" {
			return s
		}
		if base, _, found := strings.Cut(locale, "-"); found {
			if s, ok := names[base].(string); ok && s != "" {
				return s
			}
		}
	}
	if s, ok := names["en"].(string); ok && s != "" {
		return s
	}
	for _, v := range names {
		if s, ok := v.(string); ok && s != "" {
			return s
		}
	}
	return ""
}

func asUint(v any) uint64 {
	switch n := v.(type) {
	case uint64:
		return n
	case int64:
		if n >= 0 {
			return uint64(n)
		}
	}
	return 0
}

const maxDecodeDepth = 32

func decodeValue(section []byte, offset, depth int) (any, int, error) {
	if depth > maxDecodeDepth || offset < 0 || offset >= len(section) {
		return nil, offset, errors.New("mmdb decode out of bounds")
	}
	ctrl := section[offset]
	offset++
	typ := ctrl >> 5
	size := int(ctrl & 0x1F)
	if typ == 0 {
		if offset >= len(section) {
			return nil, offset, errors.New("mmdb extended type out of bounds")
		}
		typ = section[offset] + 7
		offset++
	}
	// Pointer (type 1) encodes its offset directly in the size bits.
	if typ == 1 {
		ptr, next, err := decodePointer(section, offset, size)
		if err != nil {
			return nil, next, err
		}
		val, _, err := decodeValue(section, ptr, depth+1)
		return val, next, err
	}
	// Boolean (type 14) encodes value in size bits (0 or 1), no payload bytes.
	if typ == 14 {
		return size != 0, offset, nil
	}
	var err error
	size, offset, err = decodeSize(section, offset, size)
	if err != nil {
		return nil, offset, err
	}
	switch typ {
	case 2: // UTF-8 string
		if offset+size > len(section) {
			return nil, offset, errors.New("mmdb string out of bounds")
		}
		return string(section[offset : offset+size]), offset + size, nil
	case 3: // double (8 bytes)
		if size != 8 || offset+8 > len(section) {
			return nil, offset, errors.New("mmdb double out of bounds")
		}
		return math.Float64frombits(binary.BigEndian.Uint64(section[offset : offset+8])), offset + 8, nil
	case 4: // bytes
		if offset+size > len(section) {
			return nil, offset, errors.New("mmdb bytes out of bounds")
		}
		out := make([]byte, size)
		copy(out, section[offset:offset+size])
		return out, offset + size, nil
	case 5, 6, 9, 10: // uint16, uint32, uint64, uint128 (up to 8 bytes decoded as uint64)
		if offset+size > len(section) {
			return nil, offset, errors.New("mmdb uint out of bounds")
		}
		var n uint64
		for _, b := range section[offset : offset+size] {
			n = (n << 8) | uint64(b)
		}
		return n, offset + size, nil
	case 8: // int32
		if size > 4 || offset+size > len(section) {
			return nil, offset, errors.New("mmdb int32 out of bounds")
		}
		var n uint32
		for _, b := range section[offset : offset+size] {
			n = (n << 8) | uint32(b)
		}
		return int64(int32(n)), offset + size, nil
	case 15: // float32
		if size != 4 || offset+4 > len(section) {
			return nil, offset, errors.New("mmdb float out of bounds")
		}
		return float64(math.Float32frombits(binary.BigEndian.Uint32(section[offset : offset+4]))), offset + 4, nil
	case 7: // map
		m := make(map[string]any, min(size, 64))
		for range size {
			var kRaw any
			kRaw, offset, err = decodeValue(section, offset, depth+1)
			if err != nil {
				return nil, offset, err
			}
			k, ok := kRaw.(string)
			if !ok {
				return nil, offset, errors.New("mmdb map key is not a string")
			}
			var v any
			v, offset, err = decodeValue(section, offset, depth+1)
			if err != nil {
				return nil, offset, err
			}
			m[k] = v
		}
		return m, offset, nil
	case 11: // array
		arr := make([]any, 0, min(size, 64))
		for range size {
			var v any
			v, offset, err = decodeValue(section, offset, depth+1)
			if err != nil {
				return nil, offset, err
			}
			arr = append(arr, v)
		}
		return arr, offset, nil
	default:
		if offset+size > len(section) {
			return nil, offset, errors.New("mmdb skip out of bounds")
		}
		return nil, offset + size, nil
	}
}

func decodePointer(section []byte, offset, size int) (int, int, error) {
	ptrSize := (size >> 3) & 0x03
	val := size & 0x07
	switch ptrSize {
	case 0:
		if offset >= len(section) {
			return 0, offset, errors.New("mmdb pointer0 out of bounds")
		}
		return (val << 8) | int(section[offset]), offset + 1, nil
	case 1:
		if offset+2 > len(section) {
			return 0, offset, errors.New("mmdb pointer1 out of bounds")
		}
		return ((val << 16) | int(section[offset])<<8 | int(section[offset+1])) + 2048, offset + 2, nil
	case 2:
		if offset+3 > len(section) {
			return 0, offset, errors.New("mmdb pointer2 out of bounds")
		}
		return ((val << 24) | int(section[offset])<<16 | int(section[offset+1])<<8 | int(section[offset+2])) + 526336, offset + 3, nil
	case 3:
		if offset+4 > len(section) {
			return 0, offset, errors.New("mmdb pointer3 out of bounds")
		}
		return int(binary.BigEndian.Uint32(section[offset : offset+4])), offset + 4, nil
	}
	return 0, offset, errors.New("invalid mmdb pointer")
}

func decodeSize(section []byte, offset, size int) (int, int, error) {
	switch size {
	case 29:
		if offset >= len(section) {
			return 0, offset, errors.New("mmdb size29 out of bounds")
		}
		return 29 + int(section[offset]), offset + 1, nil
	case 30:
		if offset+2 > len(section) {
			return 0, offset, errors.New("mmdb size30 out of bounds")
		}
		return 285 + int(binary.BigEndian.Uint16(section[offset:offset+2])), offset + 2, nil
	case 31:
		if offset+3 > len(section) {
			return 0, offset, errors.New("mmdb size31 out of bounds")
		}
		return 65821 + (int(section[offset])<<16 | int(section[offset+1])<<8 | int(section[offset+2])), offset + 3, nil
	default:
		return size, offset, nil
	}
}
