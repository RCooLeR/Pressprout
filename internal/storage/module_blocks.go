package storage

import (
	"context"
	"database/sql"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/address"
	"github.com/RCooLeR/Pressprout/internal/diagnostics"
)

const (
	maxModuleBlockInputs = 1000
	moduleBlockBatchSize = 200
)

// ModuleBlockTarget carries the public title, same-origin escaped path, and type key.
type ModuleBlockTarget struct {
	Title, Path, TypeKey string
}

// PublicModuleBlocks reads enabled installed packages and, when at least one
// requested package is eligible, public target articles from one snapshot.
// The caller checks package identity against its compiled registry before
// rendering any block.
func (s *Store) PublicModuleBlocks(ctx context.Context, site, host uuid.UUID, locale string, owners []string, targets []uuid.UUID) (map[string]ModulePackage, map[uuid.UUID]ModuleBlockTarget, error) {
	packages := make(map[string]ModulePackage)
	articles := make(map[uuid.UUID]ModuleBlockTarget)
	if len(owners) == 0 && len(targets) == 0 {
		return packages, articles, nil
	}
	locale, err := normalizeLocale(locale)
	if err != nil || site == uuid.Nil || host == uuid.Nil || len(owners) > maxModuleBlockInputs || len(targets) > maxModuleBlockInputs {
		return nil, nil, ErrInvalid
	}
	uniqueOwners := make(map[string]struct{}, len(owners))
	for _, owner := range owners {
		if validInstalledModuleID(owner) {
			uniqueOwners[owner] = struct{}{}
		}
	}
	if len(uniqueOwners) == 0 {
		return packages, articles, nil
	}
	uniqueTargets := make(map[uuid.UUID]struct{}, len(targets))
	for _, target := range targets {
		if target != uuid.Nil {
			uniqueTargets[target] = struct{}{}
		}
	}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return nil, nil, err
	}
	defer tx.Rollback()
	for batch := range slices.Chunk(slices.Collect(maps.Keys(uniqueOwners)), moduleBlockBatchSize) {
		if err := s.publicModuleBlockPackages(ctx, tx, batch, packages); err != nil {
			return nil, nil, err
		}
	}
	if len(packages) == 0 {
		return packages, articles, nil
	}
	if len(uniqueTargets) > 0 {
		policy, err := s.addressPolicy(ctx, tx, site, host)
		if err != nil {
			return nil, nil, err
		}
		for batch := range slices.Chunk(slices.Collect(maps.Keys(uniqueTargets)), moduleBlockBatchSize) {
			if err := s.publicModuleBlockTargets(ctx, tx, site, host, locale, policy, batch, articles); err != nil {
				return nil, nil, err
			}
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, nil, err
	}
	return packages, articles, nil
}

func (s *Store) publicModuleBlockPackages(ctx context.Context, tx *sql.Tx, owners []string, packages map[string]ModulePackage) error {
	query := "SELECT module_id,package_version,package_digest FROM module_states WHERE enabled=TRUE AND module_id IN (" +
		strings.Repeat("?,", len(owners)-1) + "?)"
	args := make([]any, 0, len(owners))
	for _, owner := range owners {
		args = append(args, owner)
	}
	defer diagnostics.SQL(ctx, "public_module_block_packages", query, time.Now())
	rows, err := tx.QueryContext(ctx, s.bind(query), args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var pkg ModulePackage
		if err := rows.Scan(&pkg.ID, &pkg.Version, &pkg.Digest); err != nil {
			return err
		}
		if validModulePackage(pkg) {
			packages[pkg.ID] = pkg
		}
	}
	return rows.Err()
}

func (s *Store) publicModuleBlockTargets(ctx context.Context, tx *sql.Tx, site, host uuid.UUID, locale string, policy address.Policy, targets []uuid.UUID, articles map[uuid.UUID]ModuleBlockTarget) error {
	query := `SELECT p.content_id,p.host_id,p.title,p.canonical_path,t.api_key FROM published_items p` + publicArticleTargetJoins + `
		JOIN article_revisions a ON a.content_id=p.content_id AND a.type_id=p.type_id AND a.revision=p.revision` +
		publicArticleTargetPredicate + strings.Repeat("?,", len(targets)-1) + "?)"
	args := []any{s.id(site), s.id(host), locale}
	for _, id := range targets {
		args = append(args, s.id(id))
	}
	defer diagnostics.SQL(ctx, "public_module_block_targets", query, time.Now())
	rows, err := tx.QueryContext(ctx, s.bind(query), args...)
	if err != nil {
		return err
	}
	type blockRow struct {
		id     uuid.UUID
		hostID uuid.UUID
		target ModuleBlockTarget
	}
	var fetched []blockRow
	for rows.Next() {
		var r blockRow
		if err := rows.Scan(&r.id, &r.hostID, &r.target.Title, &r.target.Path, &r.target.TypeKey); err != nil {
			rows.Close()
			return err
		}
		fetched = append(fetched, r)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	if err := rows.Close(); err != nil {
		return err
	}
	policies := map[uuid.UUID]address.Policy{host: policy}
	for _, r := range fetched {
		targetPolicy, err := s.cachedHostAddressPolicy(ctx, tx, site, r.hostID, policies)
		if err != nil {
			return err
		}
		if href, ok := targetPolicy.PublicHref(r.target.Path); ok {
			r.target.Path = href
			articles[r.id] = r.target
		}
	}
	return nil
}
