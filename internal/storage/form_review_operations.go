package storage

import (
	"context"
	"database/sql"
	"errors"
	"github.com/google/uuid"
	"time"
)

// FormReviewRelease pins the current field policy as well as the issuing
// credential. A receipt's retained schema supplies labels, never authority.
type FormReviewRelease struct {
	OperationRelease
	typ    uuid.UUID
	schema int64
}

type formReviewAccess struct {
	reach   Reach
	locale  string
	typ     uuid.UUID
	empty   bool
	release OperationRelease
}

func (s *Store) lockFormReviewOperation(ctx context.Context, tx *sql.Tx, a OperationAuthority, op string) (formReviewAccess, time.Time, error) {
	if op != "listFormSubmissions" && op != "getFormSubmission" && op != "createDraftFromFormSubmission" {
		return formReviewAccess{}, time.Time{}, ErrEditorialCredentials
	}
	acc, expiry, key, oauth, err := s.lockOperationCredential(ctx, tx, a, op)
	if err != nil {
		return formReviewAccess{}, expiry, err
	}
	if !acc.Anywhere(CapForms) {
		return formReviewAccess{}, expiry, ErrForbidden
	}
	if op == "createDraftFromFormSubmission" && !acc.Anywhere(CapContent) {
		return formReviewAccess{}, expiry, ErrForbidden
	}
	reach := acc.Reach(CapForms)
	localeLimit := key.policy.locale
	if localeLimit != "" {
		reach = reach.Narrow(localeLimit)
	}
	result := formReviewAccess{
		reach:   reach,
		locale:  localeLimit,
		empty:   reach.Empty(),
		release: OperationRelease{store: s, authority: a, operation: op, access: acc, key: key, oauth: oauth},
	}
	return result, expiry, nil
}

func (s *Store) formReviewSchema(ctx context.Context, tx *sql.Tx, site, typ uuid.UUID) (int64, error) {
	lock := " FOR SHARE"
	if s.engine != PostgreSQL {
		lock = " LOCK IN SHARE MODE"
	}
	var version int64
	err := tx.QueryRowContext(ctx, s.bind("SELECT active_schema_version FROM content_types WHERE site_id=? AND type_id=?"+lock), s.id(site), s.id(typ)).Scan(&version)
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrNotFound
	}
	return version, err
}

func (s *Store) ReadOperationFormReceipts(ctx context.Context, a OperationAuthority, filter FormReceiptFilter, after *FormReceiptCursor, limit int) ([]ReviewFormReceipt, FormReviewRelease, error) {
	return readFormReceiptPage(ctx, s, a, "listFormSubmissions", filter, after, limit, s.listFormReceipts)
}

// ReadOperationFormSubmissions reads one page of receipts with their submitted fields, under the
// authority that reads one. Every page checks that authority again.
func (s *Store) ReadOperationFormSubmissions(ctx context.Context, a OperationAuthority, filter FormReceiptFilter, after *FormReceiptCursor, limit int) ([]FormReceiptDetail, FormReviewRelease, error) {
	return readFormReceiptPage(ctx, s, a, "getFormSubmission", filter, after, limit, s.listFormReceiptDetails)
}

type formReceiptPageReader[T any] func(ctx context.Context, tx *sql.Tx, site uuid.UUID, reach Reach, typ uuid.UUID, filter FormReceiptFilter, after *FormReceiptCursor, limit int) ([]T, error)

func readFormReceiptPage[T any](ctx context.Context, s *Store, a OperationAuthority, op string, filter FormReceiptFilter, after *FormReceiptCursor, limit int, read formReceiptPageReader[T]) ([]T, FormReviewRelease, error) {
	if limit < 1 || limit > 101 || !after.valid() || !filter.valid() {
		return nil, FormReviewRelease{}, ErrInvalid
	}
	var items []T
	var release FormReviewRelease
	err := s.runWrite(ctx, func(tx *sql.Tx) error {
		access, expiry, err := s.lockFormReviewOperation(ctx, tx, a, op)
		if err != nil {
			return err
		}
		release = FormReviewRelease{OperationRelease: access.release}
		release.correlation = uuid.New()
		items = []T{}
		if !access.empty {
			items, err = read(ctx, tx, a.SiteID, access.reach, access.typ, filter, after, limit)
		}
		if err != nil {
			return err
		}
		if err = s.siteOperationEvent(ctx, tx, release.OperationRelease, "operation_prepared", "prepared"); err != nil {
			return err
		}
		if !s.now().Before(expiry) {
			return ErrEditorialCredentials
		}
		return nil
	})
	if err != nil {
		if release.store == s {
			if fence := s.fenceFormReviewRelease(ctx, release, false); fence != nil {
				return nil, FormReviewRelease{}, fence
			}
		}
		return nil, FormReviewRelease{}, err
	}
	return items, release, nil
}

func (s *Store) ReadOperationFormSubmission(ctx context.Context, a OperationAuthority, key string, id uuid.UUID) (FormReceiptDetail, FormReviewRelease, error) {
	if !formKeyPattern.MatchString(key) || id == uuid.Nil {
		return FormReceiptDetail{}, FormReviewRelease{}, ErrInvalid
	}
	var detail FormReceiptDetail
	var release FormReviewRelease
	err := s.runWrite(ctx, func(tx *sql.Tx) error {
		access, expiry, err := s.lockFormReviewOperation(ctx, tx, a, "getFormSubmission")
		if err != nil {
			return err
		}
		release = FormReviewRelease{OperationRelease: access.release}
		release.correlation = uuid.New()
		if access.empty {
			return ErrNotFound
		}
		rec, raw, err := s.reviewFormSubmission(ctx, tx, a.SiteID, key, id, access.reach, false)
		if err != nil {
			return err
		}
		if access.typ != uuid.Nil && rec.TypeID != access.typ {
			return ErrNotFound
		}
		release.typ = rec.TypeID
		release.schema, err = s.formReviewSchema(ctx, tx, a.SiteID, rec.TypeID)
		if err != nil {
			return err
		}
		detail, err = s.formReceiptDetail(ctx, tx, rec, raw)
		if err != nil {
			return err
		}
		if err = s.siteOperationEvent(ctx, tx, release.OperationRelease, "operation_prepared", "prepared"); err != nil {
			return err
		}
		if !s.now().Before(expiry) {
			return ErrEditorialCredentials
		}
		return nil
	})
	if err != nil {
		if release.store == s {
			if fence := s.fenceFormReviewRelease(ctx, release, false); fence != nil {
				return FormReceiptDetail{}, FormReviewRelease{}, fence
			}
		}
		return FormReceiptDetail{}, FormReviewRelease{}, err
	}
	return detail, release, nil
}

func (s *Store) FenceFormReviewRelease(ctx context.Context, release FormReviewRelease) error {
	return s.fenceFormReviewRelease(ctx, release, true)
}

// A failed preparation still needs a current authority check. Its transaction
// rolled back, so there is no prepared or committed event to pair with a release.
func (s *Store) fenceFormReviewRelease(ctx context.Context, release FormReviewRelease, audit bool) error {
	if release.store != s {
		return ErrEditorialCredentials
	}
	return s.runWrite(ctx, func(tx *sql.Tx) error {
		access, expiry, err := s.lockFormReviewOperation(ctx, tx, release.authority, release.operation)
		if err != nil {
			return err
		}
		if !access.release.access.Equal(release.access) || access.release.key != release.key || access.release.oauth != release.oauth {
			return ErrEditorialCredentials
		}
		if release.typ != uuid.Nil {
			version, err := s.formReviewSchema(ctx, tx, release.authority.SiteID, release.typ)
			if err != nil {
				return err
			}
			if version != release.schema {
				return ErrEditorialCredentials
			}
		}
		if release.content != uuid.Nil {
			var gardenID, typ, ownerID uuid.UUID
			var locale string
			err := tx.QueryRowContext(ctx, s.bind("SELECT garden_id,type_id,owner_id,locale FROM content_items WHERE site_id=? AND content_id=?"), s.id(release.authority.SiteID), s.id(release.content)).Scan(&gardenID, &typ, &ownerID, &locale)
			if err != nil {
				return ErrEditorialCredentials
			}
			if typ != release.typ || locale != release.locale || !access.release.access.Item(CapContent, TargetFor(gardenID, locale, typ, ownerID)) || access.locale != "" && locale != access.locale || access.typ != uuid.Nil && typ != access.typ {
				return ErrEditorialCredentials
			}
		}
		if audit {
			if err = s.siteOperationEvent(ctx, tx, release.OperationRelease, "release_authorized", "authorized"); err != nil {
				return err
			}
		}
		if !s.now().Before(expiry) {
			return ErrEditorialCredentials
		}
		return nil
	})
}
