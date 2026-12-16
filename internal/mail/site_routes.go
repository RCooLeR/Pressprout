package mail

import (
	"context"
	"sync"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/storage"
)

// SiteRoutes reloads the site's stored routes. Before routes have ever been
// configured, it sends directly through the recipient's MX with verified TLS.
// Removed, invalid or unreadable routes stop delivery; they never select the
// built-in sender or retain a configuration the operator replaced.
type SiteRoutes struct {
	store       siteRoutesReader
	siteID      uuid.UUID
	secretsDir  string
	recoveryKey *RecoveryKey

	refreshMu       sync.Mutex
	mu              sync.Mutex
	routes          *Routes
	generation      int64
	change          int64
	problem         string
	loaded          bool
	builtinFallback *Routes
}

type siteRoutesReader interface {
	MailRoutesSnapshot(context.Context, uuid.UUID) (storage.MailRoutesSnapshot, error)
}

// NewSiteRoutes prepares automatic delivery; call Refresh to read the site's
// authoritative routes before sending. Saving then removing routes disables
// the built-in fallback, including after a worker restart.
func NewSiteRoutes(store *storage.Store, siteID uuid.UUID, secretsDir string, recoveryKey *RecoveryKey) *SiteRoutes {
	return &SiteRoutes{store: store, siteID: siteID, secretsDir: secretsDir, recoveryKey: recoveryKey,
		builtinFallback: &Routes{defaultKey: "built-in-direct", site: true,
			connections: map[string]namedConnection{"built-in-direct": {transport: &directTransport{recoveryKey: recoveryKey}}}}}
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
		if routes, err = LoadSiteRoutes(snapshot.Document, s.secretsDir, s.recoveryKey); err != nil {
			// Configuration errors name at most a connection key, never a
			// host, username, path or secret.
			routes, problem = nil, err.Error()
		}
	} else if snapshot.Generation == 0 && len(snapshot.Document) == 0 {
		routes = s.builtinFallback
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
