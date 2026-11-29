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
// document, or the current one cannot be loaded on this host (a credential
// file is missing, say), it delivers nothing and reports why: it never keeps
// sending through routes the operator replaced.
type SiteRoutes struct {
	store       *storage.Store
	siteID      uuid.UUID
	recoveryKey *RecoveryKey

	mu         sync.Mutex
	routes     *Routes
	generation int64
	problem    string
}

// NewSiteRoutes prepares a transport for the site's routes; call Refresh to load them.
func NewSiteRoutes(store *storage.Store, siteID uuid.UUID, recoveryKey *RecoveryKey) *SiteRoutes {
	return &SiteRoutes{store: store, siteID: siteID, recoveryKey: recoveryKey}
}

func (s *SiteRoutes) state() (*Routes, int64, string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.routes, s.generation, s.problem
}

// Refresh reloads the document when its version differs from the loaded one
// and reports whether the transport changed.
func (s *SiteRoutes) Refresh(ctx context.Context) (bool, error) {
	version, err := s.store.MailRoutesVersion(ctx, s.siteID)
	if err != nil {
		return false, err
	}
	s.mu.Lock()
	current, problem := s.generation, s.problem
	s.mu.Unlock()
	if version == current && (version != 0 || problem == "") {
		return false, nil
	}
	var routes *Routes
	problem = ""
	if version != 0 {
		stored, err := s.store.MailRoutes(ctx, s.siteID)
		if err != nil {
			return false, err
		}
		version = stored.Version
		if routes, err = LoadSiteRoutes(stored.Document, s.recoveryKey); err != nil {
			// Configuration errors name at most a connection key, never a
			// host, username, path or secret.
			routes, problem = nil, err.Error()
		}
	}
	s.mu.Lock()
	s.routes, s.generation, s.problem = routes, version, problem
	s.mu.Unlock()
	return true, nil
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
