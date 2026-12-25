package storage

import (
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
	"fmt"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/password"
)

// ArticlePasswordGate is the password policy for one private published edition.
type ArticlePasswordGate struct {
	SiteID, HostID, ContentID, Epoch uuid.UUID
	Revision, Generation             int64
	Path, Locale                     string
	Verifier                         string   `json:"-"`
	Key                              [32]byte `json:"-"`
}

const privateArticlePublication = ` FROM published_items p
	JOIN content_items i ON i.site_id=p.site_id AND i.content_id=p.content_id AND i.trashed=FALSE
		AND i.publication_generation=p.publication_generation
	JOIN content_types t ON t.site_id=p.site_id AND t.type_id=p.type_id AND t.provisioning_state='active'
	JOIN routes r ON r.site_id=p.site_id AND r.host_id=p.host_id AND r.normalized_path=p.canonical_path
		AND r.content_id=p.content_id AND r.kind='canonical'`

const currentArticlePassword = privateArticlePublication + `
	JOIN article_password_policies g ON g.site_id=p.site_id AND g.content_id=p.content_id
		AND g.host_id=p.host_id AND g.canonical_path=p.canonical_path
		AND g.revision=p.revision AND g.publication_generation=p.publication_generation`

// ArticlePasswordPolicy resolves the current private edition at its canonical route.
func (s *Store) ArticlePasswordPolicy(ctx context.Context, site, host uuid.UUID, rawPath string) (ArticlePasswordGate, error) {
	return s.articlePasswordPolicy(ctx, s.db, site, host, rawPath)
}

func (s *Store) articlePasswordPolicy(ctx context.Context, db rowQueryer, site, host uuid.UUID, rawPath string) (ArticlePasswordGate, error) {
	path, err := normalizePath(rawPath)
	if err != nil || site == uuid.Nil || host == uuid.Nil {
		return ArticlePasswordGate{}, ErrNotFound
	}
	gate := ArticlePasswordGate{SiteID: site, HostID: host}
	var signingKey []byte
	var epoch, recoverySite uuid.NullUUID
	err = db.QueryRowContext(ctx, s.bind(`SELECT p.content_id,p.revision,p.publication_generation,p.locale,p.canonical_path,
		g.verifier,g.signing_key,rs.cache_epoch,rs.site_id`+currentArticlePassword+`
		LEFT JOIN `+s.restoreTable()+` rs ON rs.singleton=1
		WHERE p.site_id=? AND p.host_id=? AND p.canonical_path=? AND p.type_id<>? AND p.visibility='private'
			AND (rs.singleton IS NULL OR rs.phase='ready')`), s.id(site), s.id(host), path, s.id(SectionTypeID(site))).
		Scan(&gate.ContentID, &gate.Revision, &gate.Generation, &gate.Locale, &gate.Path, &gate.Verifier, &signingKey, &epoch, &recoverySite)
	if errors.Is(err, sql.ErrNoRows) {
		return ArticlePasswordGate{}, ErrNotFound
	}
	if err != nil {
		return ArticlePasswordGate{}, err
	}
	if gate.Path != path {
		return ArticlePasswordGate{}, ErrNotFound
	}
	if epoch.Valid && (epoch.UUID == uuid.Nil || recoverySite.UUID != site) {
		return ArticlePasswordGate{}, ErrRestoreMaintenance
	}
	if len(signingKey) != len(gate.Key) {
		return ArticlePasswordGate{}, errors.New("invalid article password signing key")
	}
	gate.Epoch = epoch.UUID
	copy(gate.Key[:], signingKey)
	return gate, nil
}

// ArticlePasswordStatus returns whether the article has an active policy.
func (s *Store) ArticlePasswordStatus(ctx context.Context, site, content uuid.UUID) (bool, error) {
	var enabled bool
	err := s.db.QueryRowContext(ctx, s.bind("SELECT EXISTS (SELECT 1"+currentArticlePassword+
		" WHERE p.site_id=? AND p.content_id=? AND p.type_id<>? AND p.visibility='private')"),
		s.id(site), s.id(content), s.id(SectionTypeID(site))).Scan(&enabled)
	return enabled, err
}

// SetArticlePassword replaces the password policy and invalidates outstanding grants.
// An empty verifier removes any policy, including a retired one.
func (s *Store) SetArticlePassword(ctx context.Context, change PublicationChange, verifier string) error {
	if change.SiteID == uuid.Nil || change.ContentID == uuid.Nil || change.ActorID == uuid.Nil ||
		change.ExpectedVersion < 1 || verifier != "" && !password.ValidVerifier(verifier) {
		return ErrInvalid
	}
	return s.runWrite(ctx, func(tx *sql.Tx) error {
		grant, err := s.lockSiteUserGrant(ctx, tx, change.SiteID, change.ActorID)
		if err != nil {
			return err
		}
		t, err := s.lockPublicationVersion(ctx, tx, change, true)
		if err != nil {
			return err
		}
		if t.typeID == SectionTypeID(change.SiteID) || !grant.Access().Item(CapPublish, Target{Locale: t.locale}) {
			return ErrNotFound
		}
		if t.ExpectedVersion != change.ExpectedVersion {
			return ErrConflict
		}

		revision, generation, err := s.replaceArticlePassword(ctx, tx, change, verifier)
		if err != nil || revision == 0 {
			return err
		}
		if _, err = tx.ExecContext(ctx, s.bind(`UPDATE content_items SET concurrency_version=concurrency_version+1
			WHERE site_id=? AND content_id=?`), s.id(change.SiteID), s.id(change.ContentID)); err != nil {
			return err
		}
		action := "content.article_password_set"
		if verifier == "" {
			action = "content.article_password_removed"
		}
		t.generation = generation
		return s.recordPublicationAudit(ctx, tx, t, revision, action, s.now().UTC())
	})
}

func (s *Store) replaceArticlePassword(ctx context.Context, tx *sql.Tx, change PublicationChange, verifier string) (int64, int64, error) {
	site, content := s.id(change.SiteID), s.id(change.ContentID)
	var revision, generation int64
	var host uuid.UUID
	var path string
	if verifier == "" {
		err := tx.QueryRowContext(ctx, s.bind(`SELECT revision,publication_generation FROM article_password_policies
			WHERE site_id=? AND content_id=?`), site, content).Scan(&revision, &generation)
		if errors.Is(err, sql.ErrNoRows) {
			return 0, 0, nil
		}
		if err != nil {
			return 0, 0, err
		}
	} else {
		err := tx.QueryRowContext(ctx, s.bind(`SELECT p.host_id,p.canonical_path,p.revision,p.publication_generation`+
			privateArticlePublication+" WHERE p.site_id=? AND p.content_id=? AND p.visibility='private'"),
			site, content).Scan(&host, &path, &revision, &generation)
		if errors.Is(err, sql.ErrNoRows) {
			return 0, 0, fmt.Errorf("%w: article password requires a private published edition", ErrConflict)
		}
		if err != nil {
			return 0, 0, err
		}
	}
	if _, err := tx.ExecContext(ctx, s.bind("DELETE FROM article_password_policies WHERE site_id=? AND content_id=?"), site, content); err != nil {
		return 0, 0, err
	}
	if verifier != "" {
		var key [32]byte
		if _, err := rand.Read(key[:]); err != nil {
			return 0, 0, err
		}
		if _, err := tx.ExecContext(ctx, s.bind(`INSERT INTO article_password_policies
			(site_id,content_id,host_id,canonical_path,revision,publication_generation,verifier,signing_key)
			VALUES (?,?,?,?,?,?,?,?)`), site, content, s.id(host), path, revision, generation, verifier, key[:]); err != nil {
			return 0, 0, err
		}
	}
	return revision, generation, nil
}
