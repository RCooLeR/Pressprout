package analytics

import (
	"context"
	"errors"
	"net/http"
	"net/netip"
	"sync"
	"sync/atomic"
	"time"

	"github.com/RCooLeR/Pressprout/internal/storage"
)

const (
	// NoTrackCookieName marks an operator's browser on HTTPS origins so public
	// visits stay excluded from first-party statistics, 404 counts and optional
	// vendor tags even after signing out of the Desk or changing IP addresses.
	NoTrackCookieName = "__Host-pressprout-no-track"
	// NoTrackDevCookieName is the loopback HTTP companion to NoTrackCookieName.
	NoTrackDevCookieName = "pressprout_dev_no_track"

	// ExclusionRefreshInterval is how long a serving process keeps its cached
	// copy of the site's database-stored excluded IP list before reloading.
	ExclusionRefreshInterval = 15 * time.Second
)

type excludedIPContextKey struct{}

// WithExcludedIP marks a request context when its verified client address
// matches the site's or deployment's analytics exclusion list.
func WithExcludedIP(ctx context.Context, excluded bool) context.Context {
	if !excluded {
		return ctx
	}
	return context.WithValue(ctx, excludedIPContextKey{}, true)
}

// IsExcludedIP reports whether ctx was tagged as originating from an excluded
// analytics IP or CIDR range.
func IsExcludedIP(ctx context.Context) bool {
	if ctx == nil {
		return false
	}
	v, _ := ctx.Value(excludedIPContextKey{}).(bool)
	return v
}

// HasStaffCredentials reports whether r carries a Pressprout Desk session
// cookie or an Authorization header.
func HasStaffCredentials(r *http.Request) bool {
	if r == nil {
		return false
	}
	if len(r.Header.Values("Authorization")) != 0 {
		return true
	}
	for _, name := range []string{"__Host-pressprout", "pressprout_dev"} {
		if _, err := r.Cookie(name); err == nil || !errors.Is(err, http.ErrNoCookie) {
			return true
		}
	}
	return false
}

// HasNoTrackCookie reports whether r carries the operator's browser-exclusion
// cookie.
func HasNoTrackCookie(r *http.Request) bool {
	if r == nil {
		return false
	}
	for _, name := range []string{NoTrackCookieName, NoTrackDevCookieName} {
		if c, err := r.Cookie(name); err == nil && c.Value != "" {
			return true
		}
	}
	return false
}

type siteExclusionSnapshot struct {
	prefixes   []netip.Prefix
	loaded     time.Time
	generation uint64
}

// ExclusionFilter evaluates whether a resolved client IP is excluded from
// first-party analytics, 404 monitoring and optional vendor tags. It combines
// immutable deployment-level prefixes (from CLI/env) with hot-reloaded site
// prefixes stored in analytics_settings.
type ExclusionFilter struct {
	envPrefixes  []netip.Prefix
	envCanonical string
	load         func(context.Context) (string, error)
	interval     time.Duration
	now          func() time.Time

	generation atomic.Uint64
	current    atomic.Pointer[siteExclusionSnapshot]

	mu         sync.Mutex
	refreshing bool
}

// NewExclusionFilter builds a filter from an optional deployment-level IP/CIDR
// list and an optional loader for the site's database-stored excluded IP list.
func NewExclusionFilter(envRaw string, load func(context.Context) (string, error)) (*ExclusionFilter, error) {
	canonical, prefixes, err := storage.ParseAnalyticsExcludedIPs(envRaw)
	if err != nil {
		return nil, err
	}
	return &ExclusionFilter{
		envPrefixes:  prefixes,
		envCanonical: canonical,
		load:         load,
		interval:     ExclusionRefreshInterval,
		now:          time.Now,
	}, nil
}

// EnvExcludedIPs returns the canonical deployment-level IP/CIDR exclusion list.
func (f *ExclusionFilter) EnvExcludedIPs() string {
	if f == nil {
		return ""
	}
	return f.envCanonical
}

// Refresh reloads the site's excluded IP list synchronously. On failure the
// previous snapshot stays active until the next interval elapses.
func (f *ExclusionFilter) Refresh(ctx context.Context) error {
	if f == nil || f.load == nil {
		return nil
	}
	gen := f.generation.Add(1)
	raw, err := f.load(ctx)
	var prefixes []netip.Prefix
	if err == nil {
		_, prefixes, err = storage.ParseAnalyticsExcludedIPs(raw)
	}
	next := &siteExclusionSnapshot{loaded: f.now(), generation: gen}
	if err != nil {
		if old := f.current.Load(); old != nil {
			next.prefixes = old.prefixes
		}
	} else {
		next.prefixes = prefixes
	}
	f.swap(next)
	return err
}

// SetSiteExcludedIPs replaces the in-memory site exclusion snapshot immediately
// after the operator saves Analytics settings in this process.
func (f *ExclusionFilter) SetSiteExcludedIPs(raw string) {
	if f == nil {
		return
	}
	_, prefixes, err := storage.ParseAnalyticsExcludedIPs(raw)
	if err != nil {
		return
	}
	gen := f.generation.Add(1)
	f.swap(&siteExclusionSnapshot{prefixes: prefixes, loaded: f.now(), generation: gen})
}

func (f *ExclusionFilter) swap(next *siteExclusionSnapshot) {
	for {
		old := f.current.Load()
		if old != nil && old.generation > next.generation {
			return
		}
		if f.current.CompareAndSwap(old, next) {
			return
		}
	}
}

func (f *ExclusionFilter) sitePrefixes() []netip.Prefix {
	if f == nil || f.load == nil {
		return nil
	}
	cur := f.current.Load()
	if cur == nil || f.now().Sub(cur.loaded) >= f.interval {
		f.refreshInBackground()
	}
	if cur == nil {
		return nil
	}
	return cur.prefixes
}

func (f *ExclusionFilter) refreshInBackground() {
	f.mu.Lock()
	if f.refreshing {
		f.mu.Unlock()
		return
	}
	f.refreshing = true
	f.mu.Unlock()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		_ = f.Refresh(ctx)
		cancel()
		f.mu.Lock()
		f.refreshing = false
		f.mu.Unlock()
	}()
}

// ExcludedIP reports whether addr matches either the deployment-level or
// site-level excluded IP/CIDR list.
func (f *ExclusionFilter) ExcludedIP(addr netip.Addr) bool {
	if f == nil || !addr.IsValid() {
		return false
	}
	addr = addr.Unmap()
	for _, p := range f.envPrefixes {
		if p.Contains(addr) {
			return true
		}
	}
	for _, p := range f.sitePrefixes() {
		if p.Contains(addr) {
			return true
		}
	}
	return false
}
