package mail

import (
	"context"
	"sync"

	"github.com/google/uuid"

	"pressprout/internal/storage"
)

// SiteRoutes delivers through the site's stored routes document and reloads
// it when its version (the generation) changes. A worker uses it when it has
// neither a routes file nor individual SMTP settings. While the site has no
// document, it delivers nothing unless local fallback was explicitly enabled
// and routes have never been configured. If the current document cannot be
// loaded on this host (a credential file is missing, say), it delivers nothing
// and reports why: it never keeps sending through routes the operator replaced.
type SiteRoutes struct {
	store       siteRoutesReader
	siteID      uuid.UUID
	recoveryKey *RecoveryKey

	refreshMu     sync.Mutex
	mu            sync.Mutex
	routes        *Routes
	generation    int64
	change        int64
	problem       string
	loaded        bool
	localFallback *Routes
}

type siteRoutesReader interface {
	MailRoutesSnapshot(context.Context, uuid.UUID) (storage.MailRoutesSnapshot, error)
}

// NewSiteRoutes prepares a transport for the site's routes; call Refresh to load them.
func NewSiteRoutes(store *storage.Store, siteID uuid.UUID, recoveryKey *RecoveryKey) *SiteRoutes {
	return &SiteRoutes{store: store, siteID: siteID, recoveryKey: recoveryKey}
}

// NewSiteRoutesWithLocalFallback opts into a local MTA only while the site's
// mail routes have never been configured. Saving and then removing routes
// disables this fallback, including after a worker restart.
func NewSiteRoutesWithLocalFallback(store *storage.Store, siteID uuid.UUID, recoveryKey *RecoveryKey) (*SiteRoutes, error) {
	transport, err := NewSMTP(SMTPConfig{Address: "127.0.0.1:25", Mode: "plain", AllowLocalPlaintext: true, RecoveryKey: recoveryKey})
	if err != nil {
		return nil, err
	}
	s := NewSiteRoutes(store, siteID, recoveryKey)
	s.localFallback = &Routes{defaultKey: "local-server", site: true,
		connections: map[string]namedConnection{"local-server": {transport: transport}}}
	return s, nil
}

func (s *SiteRoutes) state() (*Routes, int64, string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.routes, s.generation, s.problem
}

// Refresh reloads changed routes and retries failed credential reads. Calls are
// serialized so an older load cannot replace a newer one.
func (s *SiteRoutes) Refresh(ctx context.Context) (bool, error) {
	s.refreshMu.Lock()
	defer s.refreshMu.Unlock()
	snapshot, err := s.store.MailRoutesSnapshot(ctx, s.siteID)
	if err != nil {
		s.mu.Lock()
		changed := s.routes != nil || s.problem != "could not read mail routes"
		s.routes, s.generation, s.problem, s.loaded = nil, 0, "could not read mail routes", false
		s.mu.Unlock()
		return changed, err
	}
	s.mu.Lock()
	current, change, oldProblem, loaded := s.generation, s.change, s.problem, s.loaded
	s.mu.Unlock()
	if loaded && snapshot.Version == current && snapshot.Generation == change && oldProblem == "" {
		return false, nil
	}
	var routes *Routes
	problem := ""
	if snapshot.Version != 0 {
		if routes, err = LoadSiteRoutes(snapshot.Document, s.recoveryKey); err != nil {
			// Configuration errors name at most a connection key, never a
			// host, username, path or secret.
			routes, problem = nil, err.Error()
		}
	} else if snapshot.Generation == 0 && len(snapshot.Document) == 0 {
		routes = s.localFallback
	}
	s.mu.Lock()
	s.routes, s.generation, s.change, s.problem = routes, snapshot.Version, snapshot.Generation, problem
	s.loaded = true
	s.mu.Unlock()
	return !loaded || snapshot.Version != current || snapshot.Generation != change || problem != oldProblem, nil
}

// RunNext delivers one due message through the loaded routes. Without usable
// routes it reports no work, so messages stay queued.
func (s *SiteRoutes) RunNext(ctx context.Context, store *storage.Store, siteID, mailID uuid.UUID) (storage.MailStatus, error) {
	routes, _, _ := s.state()
	if routes == nil {
		return storage.MailStatus{}, storage.ErrNotFound
	}
	return routes.RunNext(ctx, store, siteID, mailID)
}
