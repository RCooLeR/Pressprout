// Package modules connects compiled extension actions to scoped host services.
package modules

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"slices"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/modules/resourcetools"
	"github.com/RCooLeR/Pressprout/internal/rendering"
	"github.com/RCooLeR/Pressprout/internal/storage"
	"github.com/RCooLeR/Pressprout/pkg/extension"
)

var ErrForbidden = errors.New("module action requires an active operator session")

// Compile validates the bundled and operator-supplied modules as one graph.
func Compile(register ...func(*extension.Builder) error) (*extension.Registry, error) {
	builder := extension.NewBuilder()
	if err := resourcetools.Register(builder); err != nil {
		return nil, err
	}
	for _, add := range register {
		if add == nil {
			return nil, errors.New("nil module registration function")
		}
		if err := add(builder); err != nil {
			return nil, err
		}
	}
	return builder.Build()
}

type ActionRequest struct {
	ContentID uuid.UUID `json:"content_id"`
	Revision  int64     `json:"revision"`
}

type Receipt struct {
	AuditID   uuid.UUID       `json:"audit_id"`
	Action    string          `json:"action"`
	ContentID uuid.UUID       `json:"content_id"`
	Revision  int64           `json:"revision"`
	Data      json.RawMessage `json:"data"`
}

// AvailableAction describes a compiled action available for the selected revision.
type AvailableAction struct {
	ID       string `json:"id"`
	ModuleID string `json:"module_id"`
	Label    string `json:"label,omitempty"`
}

type actionStore interface {
	ModuleActionCatalog(context.Context, uuid.UUID, [32]byte, uuid.UUID, int64) (string, []storage.ModulePackage, error)
	OwnedModulePublishedTarget(context.Context, string, uuid.UUID, [32]byte, uuid.UUID, int64) (storage.ModuleTarget, error)
	RecordOwnedModuleAction(context.Context, string, uuid.UUID, [32]byte, storage.ModuleTarget, string) (uuid.UUID, error)
}

type Service struct {
	registry *extension.Registry
	store    actionStore
	actions  []catalogAction
}

func (s *Service) RunManagement(ctx context.Context, authority storage.ModuleManagementAuthority, in storage.ModuleManagementRequest) (storage.ModuleManagementReceipt, error) {
	store, ok := s.store.(*storage.Store)
	if !ok {
		return storage.ModuleManagementReceipt{}, storage.ErrInvalid
	}
	return NewManagementService(s.registry, store).Run(ctx, authority, in)
}

func (s *Service) ReadAggregate(ctx context.Context, authority storage.ModuleManagementAuthority, aggregate string, id uuid.UUID) (extension.AggregateSnapshot, error) {
	store, ok := s.store.(*storage.Store)
	if !ok {
		return extension.AggregateSnapshot{}, storage.ErrInvalid
	}
	return NewManagementService(s.registry, store).Read(ctx, authority, aggregate, id)
}

type catalogAction struct {
	spec extension.ActionSpec
	pkg  storage.ModulePackage
}

func NewService(registry *extension.Registry, store *storage.Store) *Service {
	return newService(registry, store)
}

// Manifests lists the compiled module manifests of this binary.
func (s *Service) Manifests() []extension.Manifest { return s.registry.Manifests() }

func newService(registry *extension.Registry, store actionStore) *Service {
	service := &Service{registry: registry, store: store}
	compiled := make(map[string]storage.ModulePackage)
	for _, pkg := range registry.Packages() {
		compiled[pkg.ID] = pkg
	}
	for _, manifest := range registry.Manifests() {
		for _, action := range manifest.Actions {
			service.actions = append(service.actions, catalogAction{spec: action, pkg: compiled[manifest.ID]})
		}
	}
	slices.SortFunc(service.actions, func(a, b catalogAction) int { return cmp.Compare(a.spec.ID, b.spec.ID) })
	return service
}

// AvailableActions lists the active actions for an authorized public revision.
func (s *Service) AvailableActions(ctx context.Context, siteID uuid.UUID, sessionToken string, contentID uuid.UUID, revision int64) ([]AvailableAction, error) {
	if contentID == uuid.Nil || revision < 1 {
		return nil, storage.ErrInvalid
	}
	digest, err := moduleSessionDigest(sessionToken)
	if err != nil {
		return nil, err
	}
	typeKey, packages, err := s.store.ModuleActionCatalog(ctx, siteID, digest, contentID, revision)
	if err != nil {
		return nil, err
	}
	active := make(map[string]storage.ModulePackage, len(packages))
	for _, pkg := range packages {
		active[pkg.ID] = pkg
	}
	actions := []AvailableAction{}
	for _, action := range s.actions {
		if active[action.pkg.ID] != action.pkg || (action.spec.ContentType != "" && action.spec.ContentType != typeKey) {
			continue
		}
		actions = append(actions, AvailableAction{ID: action.spec.ID, ModuleID: action.pkg.ID, Label: action.spec.Label})
	}
	return actions, nil
}

func moduleSessionDigest(token string) ([sha256.Size]byte, error) {
	codec := base64.RawURLEncoding.Strict()
	if len(token) != codec.EncodedLen(sha256.Size) {
		return [sha256.Size]byte{}, ErrForbidden
	}
	session, err := codec.DecodeString(token)
	if err != nil || len(session) != sha256.Size {
		return [sha256.Size]byte{}, ErrForbidden
	}
	return sha256.Sum256(session), nil
}

func (s *Service) Run(ctx context.Context, siteID uuid.UUID, sessionToken, action string, request ActionRequest) (Receipt, error) {
	spec, exists := s.registry.Action(action)
	owner, owned := s.registry.ActionOwner(action)
	if !exists || !owned {
		return Receipt{}, storage.ErrNotFound
	}
	if request.ContentID == uuid.Nil || request.Revision < 1 {
		return Receipt{}, storage.ErrInvalid
	}
	digest, err := moduleSessionDigest(sessionToken)
	if err != nil || spec.Permission != extension.Operate {
		return Receipt{}, ErrForbidden
	}
	target, err := s.store.OwnedModulePublishedTarget(ctx, owner, siteID, digest, request.ContentID, request.Revision)
	if err != nil {
		return Receipt{}, err
	}
	data, err := s.registry.Run(ctx, action, extension.Article{
		SiteID: siteID, ActorID: target.ActorID, ContentID: target.ContentID, Locale: target.Locale,
		TypeKey: target.TypeKey, Revision: target.Revision, Generation: target.Generation,
		Text: rendering.ArticleText(target.Body),
	})
	if errors.Is(err, extension.ErrInvalidInput) {
		return Receipt{}, storage.ErrInvalid
	}
	if err != nil {
		return Receipt{}, err
	}
	auditID, err := s.store.RecordOwnedModuleAction(ctx, owner, siteID, digest, target, action)
	if err != nil {
		return Receipt{}, err
	}
	return Receipt{auditID, action, target.ContentID, target.Revision, data}, nil
}
