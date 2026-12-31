package access

import (
	"bufio"
	"crypto/sha1"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"sync/atomic"
)

// ErrPasswordBreached indicates that a candidate account password appears in
// the operator-configured offline breached-password list.
var ErrPasswordBreached = errors.New("password appears in breached password list")

// BreachedPasswords holds a sorted, deduplicated set of lowercase 40-character
// SHA-1 hex digests loaded from an operator-supplied offline file (HIBP format).
type BreachedPasswords struct {
	hashes []string
}

var configuredBreachedPasswords atomic.Pointer[BreachedPasswords]

// SetBreachedPasswords configures the process-wide offline breached-password
// list checked when setting account passwords. Pass nil to disable the check.
func SetBreachedPasswords(list *BreachedPasswords) {
	configuredBreachedPasswords.Store(list)
}

// BreachedPasswordsList returns the active process-wide breached-password list,
// or nil when none is configured.
func BreachedPasswordsList() *BreachedPasswords {
	return configuredBreachedPasswords.Load()
}

// LoadBreachedPasswords loads SHA-1 password digests from path. Each non-empty,
// non-comment line must contain either a 40-hex-character SHA-1 digest or
// HEXHASH:COUNT (standard HIBP offline format), case-insensitive.
func LoadBreachedPasswords(path string) (*BreachedPasswords, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return ParseBreachedPasswords(f)
}

// ParseBreachedPasswords parses SHA-1 digests from r.
func ParseBreachedPasswords(r io.Reader) (*BreachedPasswords, error) {
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 0, 64<<10), 1<<20)
	var hashes []string
	lineNum := 0
	for scanner.Scan() {
		lineNum++
		line := scanner.Text()
		if lineNum == 1 {
			line = strings.TrimPrefix(line, "\xef\xbb\xbf")
		}
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		hexPart, _, _ := strings.Cut(line, ":")
		hexPart = strings.ToLower(strings.TrimSpace(hexPart))
		if !validSHA1Hex(hexPart) {
			return nil, fmt.Errorf("line %d: invalid SHA-1 digest", lineNum)
		}
		hashes = append(hashes, hexPart)
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}
	slices.Sort(hashes)
	hashes = slices.Compact(hashes)
	return &BreachedPasswords{hashes: hashes}, nil
}

func validSHA1Hex(s string) bool {
	if len(s) != 40 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return false
		}
	}
	return true
}

// Count returns the number of unique digests in the list.
func (b *BreachedPasswords) Count() int {
	if b == nil {
		return 0
	}
	return len(b.hashes)
}

// Contains reports whether password's SHA-1 digest is present in the list.
func (b *BreachedPasswords) Contains(password string) bool {
	if b == nil || len(b.hashes) == 0 {
		return false
	}
	sum := sha1.Sum([]byte(password))
	digest := hex.EncodeToString(sum[:])
	_, found := slices.BinarySearch(b.hashes, digest)
	return found
}

// ContainsHash reports whether a 40-character SHA-1 hex digest (case-insensitive)
// is present in the list.
func (b *BreachedPasswords) ContainsHash(hexHash string) bool {
	if b == nil || len(b.hashes) == 0 {
		return false
	}
	normalized := strings.ToLower(strings.TrimSpace(hexHash))
	if !validSHA1Hex(normalized) {
		return false
	}
	_, found := slices.BinarySearch(b.hashes, normalized)
	return found
}
