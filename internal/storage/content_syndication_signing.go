package storage

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"encoding/json/jsontext"
	"errors"

	"github.com/google/uuid"
)

const syndicationUpdateFormat = "pressprout.syndication"
const MaxSyndicationRequestBytes = MaxContentPackageBytes + (1 << 20)

var ErrSyndicationUnavailable = errors.New("the source does not have a configured syndication key")
var ErrSyndicationSignature = errors.New("the signed update does not match the trusted source")

type SyndicationKey struct {
	KeyID     string `json:"key_id"`
	PublicKey string `json:"public_key"`
}

type SyndicationUpdate struct {
	Format          string          `json:"format"`
	Version         int             `json:"version"`
	SourceSiteID    uuid.UUID       `json:"source_site_id"`
	SourceContentID uuid.UUID       `json:"source_content_id"`
	SourceLocale    string          `json:"source_locale"`
	Generation      int64           `json:"generation"`
	Kind            string          `json:"kind"`
	Package         *ContentPackage `json:"package,omitempty"`
	SyndicationKey
	Signature string `json:"signature"`
}

func syndicationKey(public ed25519.PublicKey) SyndicationKey {
	digest := sha256.Sum256(public)
	return SyndicationKey{KeyID: hex.EncodeToString(digest[:]), PublicKey: hex.EncodeToString(public)}
}

func decodeSyndicationKey(identity SyndicationKey) (ed25519.PublicKey, error) {
	public, err := hex.DecodeString(identity.PublicKey)
	if err != nil || len(public) != ed25519.PublicKeySize || syndicationKey(public) != identity {
		return nil, ErrSyndicationSignature
	}
	return public, nil
}

func hexPublicKey(value string) (SyndicationKey, error) {
	public, err := hex.DecodeString(value)
	if err != nil || len(public) != ed25519.PublicKeySize {
		return SyndicationKey{}, ErrSyndicationSignature
	}
	return syndicationKey(public), nil
}

func (s *Store) storedSyndicationKey(ctx context.Context, tx *sql.Tx, site uuid.UUID) (SyndicationKey, error) {
	var key SyndicationKey
	err := tx.QueryRowContext(ctx, s.bind("SELECT key_id,public_key FROM content_syndication_keys WHERE site_id=?"), s.id(site)).
		Scan(&key.KeyID, &key.PublicKey)
	if errors.Is(err, sql.ErrNoRows) {
		return key, ErrSyndicationUnavailable
	}
	return key, err
}

// RegisterSyndicationKey stores public material only. Changing an installation's
// signing identity is an explicit operator operation outside normal delivery.
func (s *Store) RegisterSyndicationKey(ctx context.Context, site, actor uuid.UUID, public ed25519.PublicKey) (SyndicationKey, error) {
	if site == uuid.Nil || actor == uuid.Nil || len(public) != ed25519.PublicKeySize {
		return SyndicationKey{}, ErrInvalid
	}
	key := syndicationKey(public)
	err := s.runWrite(ctx, func(tx *sql.Tx) error {
		grant, err := s.promotionGrant(ctx, tx, site, actor)
		if err != nil {
			return err
		}
		if !grant.Access().Site(CapSettings) {
			return ErrPromotionForbidden
		}
		prior, err := s.storedSyndicationKey(ctx, tx, site)
		if err == nil {
			if prior != key {
				return ErrConflict
			}
			return nil
		}
		if !errors.Is(err, ErrSyndicationUnavailable) {
			return err
		}
		_, err = tx.ExecContext(ctx, s.bind("INSERT INTO content_syndication_keys(site_id,key_id,public_key) VALUES (?,?,?)"),
			s.id(site), key.KeyID, key.PublicKey)
		if uniqueViolation(err) {
			return ErrConflict
		}
		return err
	})
	if err != nil {
		return SyndicationKey{}, err
	}
	return key, nil
}

func (s *Store) SyndicationIdentity(ctx context.Context, site, actor uuid.UUID) (SyndicationKey, error) {
	if site == uuid.Nil || actor == uuid.Nil {
		return SyndicationKey{}, ErrInvalid
	}
	var identity SyndicationKey
	err := s.runWrite(ctx, func(tx *sql.Tx) error {
		grant, err := s.promotionGrant(ctx, tx, site, actor)
		if err != nil {
			return err
		}
		if !grant.Access().Anywhere(CapPublish) {
			return ErrPromotionForbidden
		}
		identity, err = s.storedSyndicationKey(ctx, tx, site)
		return err
	})
	if err != nil {
		return SyndicationKey{}, err
	}
	return identity, nil
}

// ExportSyndicationUpdate signs the exact public revision or a revocation at
// the current publication generation. The caller cannot sign arbitrary JSON.
func (s *Store) ExportSyndicationUpdate(ctx context.Context, site, actor, id uuid.UUID, private ed25519.PrivateKey) (SyndicationUpdate, error) {
	if site == uuid.Nil || actor == uuid.Nil || id == uuid.Nil {
		return SyndicationUpdate{}, ErrInvalid
	}
	if len(private) != ed25519.PrivateKeySize {
		return SyndicationUpdate{}, ErrSyndicationUnavailable
	}
	var update SyndicationUpdate
	err := s.runWrite(ctx, func(tx *sql.Tx) error {
		grant, err := s.promotionGrant(ctx, tx, site, actor)
		if err != nil {
			return err
		}
		t, err := s.lockPublicationVersion(ctx, tx, PublicationChange{SiteID: site, ContentID: id, ActorID: actor}, true)
		if err != nil {
			return err
		}
		if !grant.Access().Item(CapPublish, Target{Locale: t.locale}) || !grant.Access().Item(CapReadDraft, Target{Locale: t.locale}) {
			return ErrPromotionForbidden
		}
		key, err := s.storedSyndicationKey(ctx, tx, site)
		if err != nil {
			return err
		}
		if syndicationKey(private.Public().(ed25519.PublicKey)) != key {
			return ErrSyndicationUnavailable
		}
		generation := t.generation - 1
		if generation < 1 {
			return ErrNotFound
		}
		update = SyndicationUpdate{Format: syndicationUpdateFormat, Version: 1, SourceSiteID: site,
			SourceContentID: id, SourceLocale: t.locale, Generation: generation, Kind: "revocation", SyndicationKey: key}
		var revision int64
		err = tx.QueryRowContext(ctx, s.bind("SELECT revision FROM published_items WHERE site_id=? AND content_id=? AND visibility='public'"),
			s.id(site), s.id(id)).Scan(&revision)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		budget := packageExportBudget(MaxContentPackageBytes)
		entry, err := s.exportContentPackageEntry(ctx, tx, site, grant, ContentPackageSelection{ContentID: id, Revision: revision}, &budget)
		if err != nil {
			return err
		}
		update.Kind = "update"
		update.Package = &ContentPackage{Format: contentPackageFormat, Version: contentPackageVersion, SourceSiteID: site, Entries: []ContentPackageEntry{entry}}
		return validateContentPackage(*update.Package)
	})
	if err != nil {
		return SyndicationUpdate{}, err
	}
	data, err := syndicationSigningPayload(update)
	if err != nil {
		return SyndicationUpdate{}, err
	}
	update.Signature = hex.EncodeToString(ed25519.Sign(private, data))
	return update, nil
}

func syndicationSigningPayload(update SyndicationUpdate) ([]byte, error) {
	update.Signature = ""
	data, err := json.Marshal(update)
	if err != nil || len(data) > MaxContentPackageBytes+4096 {
		return nil, ErrInvalid
	}
	payload := jsontext.Value(data)
	// Keep the exact numeric literals used by editorial field values.
	if err := payload.Canonicalize(jsontext.CanonicalizeRawInts(false), jsontext.CanonicalizeRawFloats(false)); err != nil {
		return nil, ErrInvalid
	}
	return payload, nil
}

func (update SyndicationUpdate) revision() int64 {
	if update.Package == nil {
		return 0
	}
	return update.Package.Entries[0].Revision
}

func verifySyndicationUpdate(update SyndicationUpdate) error {
	if update.Format != syndicationUpdateFormat || update.Version != 1 || update.SourceSiteID == uuid.Nil ||
		update.SourceContentID == uuid.Nil || update.Generation < 1 {
		return ErrInvalid
	}
	if canonical, err := normalizeLocale(update.SourceLocale); err != nil || canonical != update.SourceLocale {
		return ErrInvalid
	}
	switch update.Kind {
	case "update":
		if update.Package == nil || (update.Package.Version != 1 && update.Package.Version != contentPackageVersion) || update.Package.Source != nil || len(update.Package.Entries) != 1 || update.SourceSiteID != update.Package.SourceSiteID ||
			update.Package.Entries[0].ContentID != update.SourceContentID || update.Package.Entries[0].Locale != update.SourceLocale ||
			validateContentPackage(*update.Package) != nil {
			return ErrInvalid
		}
	case "revocation":
		if update.Package != nil {
			return ErrInvalid
		}
	default:
		return ErrInvalid
	}
	public, err := decodeSyndicationKey(update.SyndicationKey)
	if err != nil {
		return err
	}
	data, err := syndicationSigningPayload(update)
	if err != nil {
		return err
	}
	signature, err := hex.DecodeString(update.Signature)
	if err != nil || len(signature) != ed25519.SignatureSize || hex.EncodeToString(signature) != update.Signature ||
		!ed25519.Verify(public, data, signature) {
		return ErrSyndicationSignature
	}
	return nil
}
