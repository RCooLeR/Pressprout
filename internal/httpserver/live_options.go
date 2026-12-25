package httpserver

import "sync/atomic"

// LiveOptionsSnapshot holds non-secret public runtime options that operators can
// change from Settings › Operations without restarting the server.
type LiveOptionsSnapshot struct {
	SearchFallbackLocale        string
	ContentFallbackLocale       string
	NewsPublicationName         string
	TraceEvery                  uint64
	MaintenanceMode             bool
	MaintenanceMessage          string
	PublicContentSecurityPolicy string
}

// LiveOptions provides lock-free reads and atomic updates of runtime site options.
type LiveOptions struct {
	current atomic.Pointer[LiveOptionsSnapshot]
}

// NewLiveOptions constructs a LiveOptions holder initialized with snap.
func NewLiveOptions(snap LiveOptionsSnapshot) *LiveOptions {
	o := &LiveOptions{}
	o.Update(snap)
	return o
}

// Update atomically replaces the active runtime options snapshot.
func (o *LiveOptions) Update(snap LiveOptionsSnapshot) {
	if o == nil {
		return
	}
	copySnap := snap
	o.current.Store(&copySnap)
}

// Snapshot returns the current runtime options.
func (o *LiveOptions) Snapshot() LiveOptionsSnapshot {
	if o == nil {
		return LiveOptionsSnapshot{}
	}
	if snap := o.current.Load(); snap != nil {
		return *snap
	}
	return LiveOptionsSnapshot{}
}

func (h *publicHandler) activeSearchFallback() string {
	if h.liveOptions != nil {
		return h.liveOptions.Snapshot().SearchFallbackLocale
	}
	return h.searchFallbackLocale
}

func (h *publicHandler) activeContentFallback() string {
	if h.liveOptions != nil {
		return h.liveOptions.Snapshot().ContentFallbackLocale
	}
	return h.contentFallbackLocale
}

func (h *publicHandler) activeTraceEvery() uint64 {
	if h.liveOptions != nil {
		return h.liveOptions.Snapshot().TraceEvery
	}
	return h.traceEvery
}

func (h *publicHandler) activePublicCSP() string {
	if h.liveOptions != nil {
		return h.liveOptions.Snapshot().PublicContentSecurityPolicy
	}
	return ""
}
