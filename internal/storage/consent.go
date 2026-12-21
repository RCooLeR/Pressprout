package storage

import (
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/RCooLeR/consent"
	"github.com/google/uuid"
)

const maxConsentRevision int64 = 4503599627370494

// ConsentSetting configures the site's public choice controls while the
// consent module is on. GA4 remains owned by MeasurementSetting; an operator
// cannot declare a second GA4 destination.
type ConsentSetting struct {
	Notices              map[string]consent.Notice `json:"notices"`
	ChoiceTTLDays        int                       `json:"choice_ttl_days"`
	RememberUntilChange  bool                      `json:"remember_until_change,omitempty"`
	ReceiptRetentionDays int                       `json:"receipt_retention_days"`
	Services             []consent.Service         `json:"services"`
	Regional             *consent.RegionalPolicy   `json:"regional"`
	// Vendors holds the tag manager and advertising options (consent mode,
	// GA4 delivery beside GTM, Google region defaults). Nil means basic mode.
	Vendors *consent.VendorSettings `json:"vendors,omitempty"`
	Version int64                   `json:"version"`
}

// Exclude references to an inactive managed service from the effective policy.
// Keep the saved delivery choice and regional exclusions for reactivation.
func withoutGA4Coupling(setting ConsentSetting) ConsentSetting {
	if setting.Regional != nil && len(setting.Regional.BlockedServices) != 0 {
		regional := *setting.Regional
		regional.BlockedServices = nil
		for profile, ids := range setting.Regional.BlockedServices {
			if i := slices.Index(ids, "ga4"); i >= 0 {
				ids = slices.Delete(slices.Clone(ids), i, i+1)
			}
			if len(ids) != 0 {
				if regional.BlockedServices == nil {
					regional.BlockedServices = make(map[string][]string)
				}
				regional.BlockedServices[profile] = ids
			}
		}
		setting.Regional = &regional
	}
	if setting.Vendors == nil || setting.Vendors.Google == nil || setting.Vendors.Google.GA4Delivery == "" {
		return setting
	}
	vendors, google := *setting.Vendors, *setting.Vendors.Google
	google.GA4Delivery = ""
	vendors.Google = &google
	setting.Vendors = &vendors
	return setting
}

// vendorsColumn stores absent vendor settings as NULL, so a downgrade can tell
// whether any site configured them.
func vendorsColumn(vendors *consent.VendorSettings) (any, error) {
	if vendors == nil {
		return nil, nil
	}
	raw, err := json.Marshal(vendors)
	if err != nil || len(raw) > consent.MaxPolicyBytes {
		return nil, ErrInvalid
	}
	return string(raw), nil
}

func parseVendorsColumn(raw sql.NullString) (*consent.VendorSettings, error) {
	if !raw.Valid {
		return nil, nil
	}
	var vendors *consent.VendorSettings
	if len(raw.String) > consent.MaxPolicyBytes || json.Unmarshal([]byte(raw.String), &vendors) != nil {
		return nil, ErrInvalid
	}
	return vendors, nil
}

func defaultConsentRegional() *consent.RegionalPolicy {
	return &consent.RegionalPolicy{RulesVersion: consent.RegionalRulesVersion, ApplicableProfiles: []string{}}
}

func defaultConsentSetting() ConsentSetting {
	return ConsentSetting{Regional: defaultConsentRegional(), Notices: map[string]consent.Notice{"en": {Title: "Privacy preferences", Description: "Choose which optional services this site may use. You can change or withdraw your choice at any time.", PrivacyURL: "/"}, "uk": {Title: "Налаштування приватності", Description: "Виберіть необов'язкові сервіси для цього сайту. Ви можете змінити або відкликати свій вибір будь-коли.", PrivacyURL: "/"}}, ChoiceTTLDays: 180, ReceiptRetentionDays: 365, Services: []consent.Service{}}
}

func (s *Store) ensureConsentSettingsTx(ctx context.Context, tx *sql.Tx, site uuid.UUID) error {
	setting := defaultConsentSetting()
	notices, _ := json.Marshal(setting.Notices)
	query := "INSERT INTO consent_settings(site_id,notices_json,choice_ttl_days,receipt_retention_days,services_json,settings_version) VALUES (?,?,?,?,?,0) ON CONFLICT(site_id) DO NOTHING"
	if s.engine != PostgreSQL {
		query = "INSERT IGNORE INTO consent_settings(site_id,notices_json,choice_ttl_days,receipt_retention_days,services_json,settings_version) VALUES (?,?,?,?,?,0)"
	}
	if _, err := tx.ExecContext(ctx, s.bind(query), s.id(site), string(notices), setting.ChoiceTTLDays, setting.ReceiptRetentionDays, "[]"); err != nil {
		return err
	}
	var version int64
	return tx.QueryRowContext(ctx, s.bind("SELECT settings_version FROM consent_settings WHERE site_id=? FOR UPDATE"), s.id(site)).Scan(&version)
}

func (s *Store) consentSettingTx(ctx context.Context, q rowQueryer, site uuid.UUID, lock bool) (ConsentSetting, error) {
	var out ConsentSetting
	var raw, notices string
	var regional, vendors sql.NullString
	query := "SELECT notices_json,choice_ttl_days,receipt_retention_days,services_json,settings_version,regional_policy_json,vendors_json,remember_until_change FROM consent_settings WHERE site_id=?"
	if lock {
		query += " FOR UPDATE"
	}
	err := q.QueryRowContext(ctx, s.bind(query), s.id(site)).Scan(&notices, &out.ChoiceTTLDays, &out.ReceiptRetentionDays, &raw, &out.Version, &regional, &vendors, &out.RememberUntilChange)
	if errors.Is(err, sql.ErrNoRows) {
		return defaultConsentSetting(), nil
	}
	if err != nil {
		return out, err
	}
	if len(raw) > consent.MaxPolicyBytes || len(notices) > consent.MaxPolicyBytes {
		return out, ErrInvalid
	}
	if err = json.Unmarshal([]byte(raw), &out.Services); err != nil {
		return out, ErrInvalid
	}
	if err = json.Unmarshal([]byte(notices), &out.Notices); err != nil {
		return out, ErrInvalid
	}
	if regional.Valid {
		if len(regional.String) > consent.MaxPolicyBytes || json.Unmarshal([]byte(regional.String), &out.Regional) != nil {
			return out, ErrInvalid
		}
	}
	if out.Regional == nil {
		out.Regional = defaultConsentRegional()
	}
	if out.Vendors, err = parseVendorsColumn(vendors); err != nil {
		return out, err
	}
	out.limitLegacyChoice()
	return out, nil
}

// Older sites could retain evidence for less time than the decision lasted.
// Shorten those choices on read without increasing the site's retention period.
func (setting *ConsentSetting) limitLegacyChoice() {
	if !setting.RememberUntilChange && setting.ChoiceTTLDays > setting.ReceiptRetentionDays {
		setting.ChoiceTTLDays = setting.ReceiptRetentionDays
	}
}

// Validate old snapshots against the old duration rule without rewriting evidence.
func validConsentSnapshot(p consent.Policy) bool {
	if !p.RememberUntilChange && p.RetentionDays >= 1 && p.RetentionDays < p.ExpiresAfterDays {
		p.RetentionDays = p.ExpiresAfterDays
	}
	return p.Validate() == nil
}

func (s *Store) GetConsentSetting(ctx context.Context, site uuid.UUID) (ConsentSetting, error) {
	if site == uuid.Nil {
		return ConsentSetting{}, ErrInvalid
	}
	return s.consentSettingTx(ctx, s.db, site, false)
}

func consentPolicy(site, epoch uuid.UUID, setting ConsentSetting, measurement MeasurementSetting) (consent.Policy, error) {
	if setting.Regional == nil {
		setting.Regional = defaultConsentRegional()
	}
	if !measurement.Enabled {
		if len(setting.Regional.BlockedServices) != 0 && setting.Regional.Validate() != nil {
			return consent.Policy{}, ErrInvalid
		}
		setting = withoutGA4Coupling(setting)
	}
	if setting.Services == nil || setting.Version < 0 || setting.Version > maxConsentRevision || measurement.Version < 0 || measurement.Version > maxConsentRevision || setting.ChoiceTTLDays < 1 || setting.ChoiceTTLDays > 730 || setting.ReceiptRetentionDays < 1 || setting.ReceiptRetentionDays > 3650 {
		return consent.Policy{}, ErrInvalid
	}
	services := append([]consent.Service{}, setting.Services...)
	for _, service := range services {
		if service.ID == "ga4" || service.Kind == "ga4" || service.Category == "necessary" {
			return consent.Policy{}, ErrInvalid
		}
	}
	if measurement.Enabled {
		if !ValidGA4MeasurementID(measurement.ID) {
			return consent.Policy{}, ErrInvalid
		}
		services = append(services, consent.Service{ID: "ga4", Processing: &consent.Processing{Sharing: true}, Name: "Google Analytics", Description: "Measures visits to eligible public articles after you allow analytics.", Provider: "Google", Category: "analytics", Kind: "ga4", Destination: "https://www.google-analytics.com", MeasurementID: measurement.ID, PolicyURL: "https://policies.google.com/privacy", Storage: []consent.Storage{{Name: "_ga", Type: "cookie", Path: "/"}, {Name: "_ga_" + strings.TrimPrefix(measurement.ID, "G-"), Type: "cookie", Path: "/"}}})
	}
	// Start at 3 so the new processing and duration rules never reuse a
	// previously published snapshot (base 2) under the same policy identity.
	policy := consent.Policy{SchemaVersion: consent.SchemaVersion, Site: site.String(), Epoch: epoch.String(), Version: 3 + setting.Version + measurement.Version, ExpiresAfterDays: setting.ChoiceTTLDays, RememberUntilChange: setting.RememberUntilChange, RetentionDays: setting.ReceiptRetentionDays, Services: services, Notices: setting.Notices, Regional: setting.Regional, Vendors: setting.Vendors}
	if err := policy.Validate(); err != nil {
		return consent.Policy{}, ErrInvalid
	}
	if raw, err := json.Marshal(policy); err != nil || len(raw) > consent.MaxPolicyBytes {
		return consent.Policy{}, ErrInvalid
	}
	return policy, nil
}

func (s *Store) consentPolicyTx(ctx context.Context, q rowQueryer, site uuid.UUID, lock bool) (ConsentSetting, consent.Policy, error) {
	setting, err := s.consentSettingTx(ctx, q, site, lock)
	if err != nil {
		return setting, consent.Policy{}, err
	}
	epoch, err := s.downloadPasswordEpoch(ctx, q, site)
	if err != nil {
		return setting, consent.Policy{}, err
	}
	var measurement MeasurementSetting
	query := "SELECT enabled,measurement_id,settings_version FROM measurement_settings WHERE site_id=?"
	if lock {
		query += " FOR UPDATE"
	}
	err = q.QueryRowContext(ctx, s.bind(query), s.id(site)).Scan(&measurement.Enabled, &measurement.ID, &measurement.Version)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return setting, consent.Policy{}, err
	}
	policy, err := consentPolicy(site, epoch, setting, measurement)
	return setting, policy, err
}

// ConsentPolicy binds a global choice to the current installation and GA4 setting.
func (s *Store) ConsentPolicy(ctx context.Context, site uuid.UUID) (ConsentSetting, consent.Policy, error) {
	if site == uuid.Nil {
		return ConsentSetting{}, consent.Policy{}, ErrInvalid
	}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return ConsentSetting{}, consent.Policy{}, err
	}
	defer tx.Rollback()
	setting, policy, err := s.consentPolicyTx(ctx, tx, site, false)
	if err == nil {
		err = tx.Commit()
	}
	return setting, policy, err
}

func (s *Store) saveConsentPolicyTx(ctx context.Context, tx *sql.Tx, site uuid.UUID, policy consent.Policy, now time.Time) error {
	raw, err := json.Marshal(policy)
	if err != nil {
		return err
	}
	var existing string
	err = tx.QueryRowContext(ctx, s.bind("SELECT policy_json FROM consent_policies WHERE site_id=? AND epoch=? AND policy_version=?"), s.id(site), policy.Epoch, policy.Version).Scan(&existing)
	if err == nil {
		var saved consent.Policy
		if json.Unmarshal([]byte(existing), &saved) != nil || !reflect.DeepEqual(saved, policy) {
			return consent.ErrConflict
		}
		return nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	_, err = tx.ExecContext(ctx, s.bind("INSERT INTO consent_policies(site_id,epoch,policy_version,policy_json,created_at) VALUES (?,?,?,?,?)"), s.id(site), policy.Epoch, policy.Version, string(raw), now)
	return err
}

type preparedConsentSetting struct {
	setting                     ConsentSetting
	regional, notices, services []byte
	vendors                     any
}

func prepareConsentSetting(site uuid.UUID, expected int64, in ConsentSetting) (preparedConsentSetting, error) {
	if site == uuid.Nil || expected < 0 || expected >= maxConsentRevision {
		return preparedConsentSetting{}, ErrInvalid
	}
	in.Version = expected + 1
	if in.Regional == nil {
		in.Regional = defaultConsentRegional()
	}
	if _, err := consentPolicy(site, uuid.Nil, in, MeasurementSetting{}); err != nil {
		return preparedConsentSetting{}, err
	}
	vendors, err := vendorsColumn(in.Vendors)
	if err != nil {
		return preparedConsentSetting{}, err
	}
	regional, err := json.Marshal(in.Regional)
	if err != nil {
		return preparedConsentSetting{}, ErrInvalid
	}
	notices, err := json.Marshal(in.Notices)
	if err != nil {
		return preparedConsentSetting{}, ErrInvalid
	}
	services, err := json.Marshal(in.Services)
	if err != nil || len(services) > consent.MaxPolicyBytes {
		return preparedConsentSetting{}, ErrInvalid
	}
	return preparedConsentSetting{in, regional, notices, services, vendors}, nil
}

// setConsentSettingTx holds the recovery, consent and measurement locks in native order.
func (s *Store) setConsentSettingTx(ctx context.Context, tx *sql.Tx, site uuid.UUID, expected int64, in preparedConsentSetting) (ConsentSetting, consent.Policy, error) {
	if err := s.readyForMeasurementTx(ctx, tx); err != nil {
		return ConsentSetting{}, consent.Policy{}, err
	}
	if err := s.ensureConsentSettingsTx(ctx, tx, site); err != nil {
		return ConsentSetting{}, consent.Policy{}, err
	}
	current, err := s.consentSettingTx(ctx, tx, site, true)
	if err != nil {
		return ConsentSetting{}, consent.Policy{}, err
	}
	if current.Version != expected {
		return ConsentSetting{}, consent.Policy{}, ErrConflict
	}
	_, err = tx.ExecContext(ctx, s.bind("UPDATE consent_settings SET notices_json=?,choice_ttl_days=?,receipt_retention_days=?,services_json=?,settings_version=?,regional_policy_json=?,vendors_json=?,remember_until_change=? WHERE site_id=?"), string(in.notices), in.setting.ChoiceTTLDays, in.setting.ReceiptRetentionDays, string(in.services), in.setting.Version, string(in.regional), in.vendors, in.setting.RememberUntilChange, s.id(site))
	if err != nil {
		return ConsentSetting{}, consent.Policy{}, err
	}
	setting, policy, err := s.consentPolicyTx(ctx, tx, site, true)
	if err != nil {
		return ConsentSetting{}, consent.Policy{}, err
	}
	if err = s.saveConsentPolicyTx(ctx, tx, site, policy, s.now().UTC()); err != nil {
		return ConsentSetting{}, consent.Policy{}, err
	}
	return setting, policy, nil
}

func (s *Store) SetConsentSetting(ctx context.Context, site uuid.UUID, expected int64, in ConsentSetting) (ConsentSetting, error) {
	prepared, err := prepareConsentSetting(site, expected, in)
	if err != nil {
		return ConsentSetting{}, err
	}
	var result ConsentSetting
	err = s.runWrite(ctx, func(tx *sql.Tx) error {
		var e error
		result, _, e = s.setConsentSettingTx(ctx, tx, site, expected, prepared)
		return e
	})
	if err != nil {
		return ConsentSetting{}, err
	}
	return result, nil
}

// ConsentReceiptStore implements durable, site-bound anonymous receipts.
type ConsentReceiptStore struct {
	Store *Store
	Site  uuid.UUID
}

func (a ConsentReceiptStore) Record(ctx context.Context, policy consent.Policy, in consent.Submission, now time.Time) (consent.Receipt, error) {
	if a.Store == nil || a.Site == uuid.Nil || policy.Site != a.Site.String() {
		return consent.Receipt{}, consent.ErrStalePolicy
	}
	if err := policy.Validate(); err != nil {
		return consent.Receipt{}, err
	}
	if err := in.Validate(policy, now); err != nil {
		return consent.Receipt{}, err
	}
	in.DecidedAt = in.DecidedAt.UTC()
	s := a.Store
	var receipt consent.Receipt
	err := s.runWrite(ctx, func(tx *sql.Tx) error {
		if err := s.readyForMeasurementTx(ctx, tx); err != nil {
			return err
		}
		if err := s.ensureConsentSettingsTx(ctx, tx, a.Site); err != nil {
			return err
		}
		_, current, err := s.consentPolicyTx(ctx, tx, a.Site, true)
		if err != nil {
			return err
		}
		if !reflect.DeepEqual(current, policy) {
			return consent.ErrStalePolicy
		}
		if err := consent.ValidateRequestPrivacy(ctx, current, in); err != nil {
			return err
		}
		var raw string
		err = tx.QueryRowContext(ctx, s.bind("SELECT receipt_json FROM consent_receipts WHERE site_id=? AND epoch=? AND event_id=?"), s.id(a.Site), in.Epoch, in.EventID).Scan(&raw)
		if err == nil {
			if json.Unmarshal([]byte(raw), &receipt) != nil {
				return ErrInvalid
			}
			if !reflect.DeepEqual(receipt.Submission, in) {
				return consent.ErrConflict
			}
			return nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if err = s.saveConsentPolicyTx(ctx, tx, a.Site, policy, now); err != nil {
			return err
		}
		receipt = consent.Receipt{ID: uuid.NewString(), Submission: in, Policy: policy, ReceivedAt: now.UTC().Truncate(time.Microsecond), ExpiresAt: now.UTC().Truncate(time.Microsecond).AddDate(0, 0, policy.RetentionDays)}
		encoded, err := json.Marshal(receipt)
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, s.bind("INSERT INTO consent_receipts(site_id,event_id,receipt_id,epoch,policy_version,receipt_json,received_at,expires_at) VALUES (?,?,?,?,?,?,?,?)"), s.id(a.Site), in.EventID, receipt.ID, in.Epoch, policy.Version, string(encoded), receipt.ReceivedAt, receipt.ExpiresAt)
		return err
	})
	// The stored deadline controls evidence retention. The visitor's
	// acknowledgement always uses the original decision's policy deadline.
	if err == nil {
		receipt.ExpiresAt = policy.ChoiceExpiry(receipt.Submission.DecidedAt)
	}
	return receipt, err
}

// Include epoch in both sort keys because versions and event IDs can recur after a restore.
type consentCursor struct {
	At      time.Time
	Epoch   string
	Version int64
	Event   string
}

func (c consentCursor) encode() string {
	raw, _ := json.Marshal(c)
	return base64.RawURLEncoding.EncodeToString(raw)
}

func decodeConsentCursor(token string, receipts bool) (consentCursor, error) {
	var c consentCursor
	if token == "" {
		return c, nil
	}
	if len(token) > 512 {
		return c, ErrInvalid
	}
	raw, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil || json.Unmarshal(raw, &c) != nil || c.At.IsZero() || uuid.Validate(c.Epoch) != nil {
		return c, ErrInvalid
	}
	if (receipts && (uuid.Validate(c.Event) != nil || c.Version != 0)) || (!receipts && (c.Event != "" || c.Version <= 0)) {
		return c, ErrInvalid
	}
	return c, nil
}

// ConsentPolicies returns a bounded inventory of retained immutable snapshots.
func (s *Store) ConsentPolicies(ctx context.Context, site uuid.UUID) ([]consent.Policy, error) {
	items, _, err := s.ConsentPoliciesPage(ctx, site, "")
	return items, err
}

func (s *Store) ConsentPoliciesPage(ctx context.Context, site uuid.UUID, token string) ([]consent.Policy, string, error) {
	c, err := decodeConsentCursor(token, false)
	if site == uuid.Nil || err != nil {
		return nil, "", ErrInvalid
	}
	query := "SELECT policy_json,created_at,policy_version,epoch FROM consent_policies WHERE site_id=?"
	args := []any{s.id(site)}
	if token != "" {
		query += " AND (created_at,policy_version,epoch)<(?,?,?)"
		args = append(args, c.At, c.Version, c.Epoch)
	}
	rows, err := s.db.QueryContext(ctx, s.bind(query+" ORDER BY created_at DESC,policy_version DESC,epoch DESC LIMIT 129"), args...)
	if err != nil {
		return nil, "", err
	}
	defer rows.Close()
	out := []consent.Policy{}
	size := 0
	for rows.Next() {
		var raw string
		var policy consent.Policy
		var key consentCursor
		if err = rows.Scan(&raw, &key.At, &key.Version, &key.Epoch); err != nil {
			return nil, "", err
		}
		// Leave room for the envelope and cursor in the 8 MiB consent response.
		if len(out) == 128 || size+len(raw) > (8<<20)-1024 {
			return out, c.encode(), nil
		}
		if len(raw) > consent.MaxPolicyBytes || json.Unmarshal([]byte(raw), &policy) != nil || !validConsentSnapshot(policy) {
			return nil, "", ErrInvalid
		}
		size += len(raw) + 1
		out = append(out, policy)
		c = key
	}
	return out, "", rows.Err()
}

// PruneConsent removes a bounded batch of expired receipts, then unreferenced
// historical policies. Database backups retain data until their own expiry.
func (s *Store) PruneConsent(ctx context.Context, site uuid.UUID) (bool, error) {
	if site == uuid.Nil {
		return false, ErrInvalid
	}
	more := false
	err := s.runWrite(ctx, func(tx *sql.Tx) error {
		if err := s.readyForMeasurementTx(ctx, tx); err != nil {
			return err
		}
		if err := s.ensureConsentSettingsTx(ctx, tx, site); err != nil {
			return err
		}
		_, current, err := s.consentPolicyTx(ctx, tx, site, true)
		if err != nil {
			return err
		}
		query := "SELECT epoch,event_id FROM consent_receipts WHERE site_id=? AND expires_at<=?"
		args := []any{s.id(site), s.now().UTC()}
		if current.RememberUntilChange {
			query += " AND NOT (epoch=? AND policy_version=?)"
			args = append(args, current.Epoch, current.Version)
		}
		rows, err := tx.QueryContext(ctx, s.bind(query+" ORDER BY expires_at LIMIT 128 FOR UPDATE"), args...)
		if err != nil {
			return err
		}
		type key struct{ epoch, event string }
		keys := []key{}
		for rows.Next() {
			var k key
			if err = rows.Scan(&k.epoch, &k.event); err != nil {
				rows.Close()
				return err
			}
			keys = append(keys, k)
		}
		if err = errors.Join(rows.Err(), rows.Close()); err != nil {
			return err
		}
		for _, k := range keys {
			if _, err = tx.ExecContext(ctx, s.bind("DELETE FROM consent_receipts WHERE site_id=? AND epoch=? AND event_id=?"), s.id(site), k.epoch, k.event); err != nil {
				return err
			}
		}
		more = len(keys) == 128
		rows, err = tx.QueryContext(ctx, s.bind(`SELECT p.epoch,p.policy_version FROM consent_policies p WHERE p.site_id=? AND NOT (p.epoch=? AND p.policy_version=?) AND NOT EXISTS (SELECT 1 FROM consent_receipts r WHERE r.site_id=p.site_id AND r.epoch=p.epoch AND r.policy_version=p.policy_version) ORDER BY p.created_at LIMIT 128`), s.id(site), current.Epoch, current.Version)
		if err != nil {
			return err
		}
		type historical struct {
			epoch   string
			version int64
		}
		policies := []historical{}
		for rows.Next() {
			var p historical
			if err = rows.Scan(&p.epoch, &p.version); err != nil {
				rows.Close()
				return err
			}
			policies = append(policies, p)
		}
		if err = errors.Join(rows.Err(), rows.Close()); err != nil {
			return err
		}
		for _, p := range policies {
			if _, err = tx.ExecContext(ctx, s.bind("DELETE FROM consent_policies WHERE site_id=? AND epoch=? AND policy_version=?"), s.id(site), p.epoch, p.version); err != nil {
				return err
			}
		}
		more = more || len(policies) == 128
		return nil
	})
	return more, err
}

// VerifyConsent validates settings, historical policies and receipts before a
// restored installation is released. Historical epochs intentionally survive.
func (s *Store) VerifyConsent(ctx context.Context) error {
	rows, err := s.db.QueryContext(ctx, "SELECT site_id,notices_json,choice_ttl_days,receipt_retention_days,services_json,settings_version,regional_policy_json,vendors_json,remember_until_change FROM consent_settings")
	if err != nil {
		return err
	}
	for rows.Next() {
		var site uuid.UUID
		var setting ConsentSetting
		var notices, services string
		var regional, vendors sql.NullString
		if err = rows.Scan(&site, &notices, &setting.ChoiceTTLDays, &setting.ReceiptRetentionDays, &services, &setting.Version, &regional, &vendors, &setting.RememberUntilChange); err != nil {
			rows.Close()
			return err
		}
		if site == uuid.Nil || len(notices) > consent.MaxPolicyBytes || len(services) > consent.MaxPolicyBytes || json.Unmarshal([]byte(notices), &setting.Notices) != nil || json.Unmarshal([]byte(services), &setting.Services) != nil {
			rows.Close()
			return ErrInvalid
		}
		if regional.Valid {
			if len(regional.String) > consent.MaxPolicyBytes || json.Unmarshal([]byte(regional.String), &setting.Regional) != nil {
				rows.Close()
				return ErrInvalid
			}
		}
		if setting.Vendors, err = parseVendorsColumn(vendors); err != nil {
			rows.Close()
			return err
		}
		setting.limitLegacyChoice()
		if _, err = consentPolicy(site, uuid.Nil, setting, MeasurementSetting{}); err != nil {
			rows.Close()
			return err
		}
	}
	if err = errors.Join(rows.Err(), rows.Close()); err != nil {
		return err
	}
	rows, err = s.db.QueryContext(ctx, "SELECT site_id,epoch,policy_version,policy_json FROM consent_policies")
	if err != nil {
		return err
	}
	for rows.Next() {
		var site uuid.UUID
		var epoch, raw string
		var version int64
		var policy consent.Policy
		if err = rows.Scan(&site, &epoch, &version, &raw); err != nil {
			rows.Close()
			return err
		}
		if site == uuid.Nil || len(raw) > consent.MaxPolicyBytes || json.Unmarshal([]byte(raw), &policy) != nil || !validConsentSnapshot(policy) || policy.Site != site.String() || policy.Epoch != epoch || policy.Version != version {
			rows.Close()
			return ErrInvalid
		}
	}
	if err = errors.Join(rows.Err(), rows.Close()); err != nil {
		return err
	}
	rows, err = s.db.QueryContext(ctx, `SELECT r.site_id,r.epoch,r.policy_version,r.event_id,r.receipt_id,r.received_at,r.expires_at,r.receipt_json,p.policy_json
 FROM consent_receipts r LEFT JOIN consent_policies p ON p.site_id=r.site_id AND p.epoch=r.epoch AND p.policy_version=r.policy_version`)
	if err != nil {
		return err
	}
	for rows.Next() {
		var site uuid.UUID
		var epoch, event, id, raw string
		var policyRaw sql.NullString
		var version int64
		var received, expires time.Time
		var receipt consent.Receipt
		var snapshot consent.Policy
		if err = rows.Scan(&site, &epoch, &version, &event, &id, &received, &expires, &raw, &policyRaw); err != nil {
			rows.Close()
			return err
		}
		if len(raw) > consent.MaxPolicyBytes+consent.MaxSubmissionBytes+4096 || !policyRaw.Valid || json.Unmarshal([]byte(raw), &receipt) != nil || json.Unmarshal([]byte(policyRaw.String), &snapshot) != nil {
			rows.Close()
			return ErrInvalid
		}
		policy := receipt.Policy
		privacyCtx := context.Background()
		if selected := receipt.Submission.Region; selected != nil {
			privacyCtx = consent.WithRequestPrivacy(privacyCtx, consent.Location{Country: selected.Country, Subdivision: selected.Subdivision, Source: selected.Source, ResolutionVersion: selected.ResolutionVersion}, receipt.Submission.PrivacySignals != nil && receipt.Submission.PrivacySignals.GPC)
		}
		if consent.ValidateRequestPrivacy(privacyCtx, policy, receipt.Submission) != nil {
			rows.Close()
			return ErrInvalid
		}
		if !validConsentSnapshot(policy) || !reflect.DeepEqual(policy, snapshot) || policy.Site != site.String() || policy.Epoch != epoch || policy.Version != version || receipt.ID != id || receipt.Submission.EventID != event || !receipt.ReceivedAt.Equal(received) || !receipt.ExpiresAt.Equal(expires) || !receipt.ExpiresAt.Equal(receipt.ReceivedAt.AddDate(0, 0, policy.RetentionDays)) || receipt.Submission.Validate(policy, receipt.ReceivedAt) != nil {
			rows.Close()
			return ErrInvalid
		}
	}
	return errors.Join(rows.Err(), rows.Close())
}

func (s *Store) publishConsentPolicyTx(ctx context.Context, tx *sql.Tx, site uuid.UUID) error {
	_, policy, err := s.consentPolicyTx(ctx, tx, site, true)
	if err != nil {
		return err
	}
	return s.saveConsentPolicyTx(ctx, tx, site, policy, s.now().UTC())
}

// ConsentPublicArticle reads the global policy and its host eligibility gate in
// one database snapshot, without using a cached article representation.
func (s *Store) ConsentPublicArticle(ctx context.Context, site, host uuid.UUID, path string) (ConsentSetting, consent.Policy, PublicRenderGate, error) {
	if site == uuid.Nil || host == uuid.Nil {
		return ConsentSetting{}, consent.Policy{}, PublicRenderGate{}, ErrInvalid
	}
	normalized, err := normalizePath(path)
	if err != nil {
		return ConsentSetting{}, consent.Policy{}, PublicRenderGate{}, err
	}
	modules := s.Modules(ctx)
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return ConsentSetting{}, consent.Policy{}, PublicRenderGate{}, err
	}
	defer tx.Rollback()
	setting, policy, err := s.consentPolicyTx(ctx, tx, site, false)
	if err != nil {
		return setting, policy, PublicRenderGate{}, err
	}
	gate, err := s.readPublicGate(ctx, tx, modules, site, host, normalized, nil, true)
	if err != nil {
		return setting, policy, PublicRenderGate{}, err
	}
	if gate.Redirect || gate.IsPostsPage || gate.Item.Path != normalized {
		return setting, policy, PublicRenderGate{}, ErrNotFound
	}
	err = tx.Commit()
	return setting, policy, gate, err
}

// ConsentReceiptSummary omits page URLs and client identifiers entirely.
type ConsentReceiptSummary struct {
	ID             string                   `json:"receipt_id"`
	EventID        string                   `json:"event_id"`
	PolicyVersion  int64                    `json:"policy_version"`
	Epoch          string                   `json:"epoch"`
	Choices        consent.Choices          `json:"choices"`
	Locale         string                   `json:"locale"`
	ReceivedAt     time.Time                `json:"received_at"`
	ExpiresAt      time.Time                `json:"expires_at"`
	Region         *consent.RegionSelection `json:"region,omitempty"`
	PrivacySignals *consent.PrivacySignals  `json:"privacy_signals,omitempty"`
	Restrictions   *consent.Processing      `json:"restrictions,omitempty"`
}

func (s *Store) ConsentReceipts(ctx context.Context, site uuid.UUID) ([]ConsentReceiptSummary, error) {
	items, _, err := s.ConsentReceiptsPage(ctx, site, "")
	return items, err
}

func (s *Store) ConsentReceiptsPage(ctx context.Context, site uuid.UUID, token string) ([]ConsentReceiptSummary, string, error) {
	c, err := decodeConsentCursor(token, true)
	if site == uuid.Nil || err != nil {
		return nil, "", ErrInvalid
	}
	query := "SELECT receipt_json,received_at,event_id,epoch FROM consent_receipts WHERE site_id=?"
	args := []any{s.id(site)}
	if token != "" {
		query += " AND (received_at,event_id,epoch)<(?,?,?)"
		args = append(args, c.At, c.Event, c.Epoch)
	}
	rows, err := s.db.QueryContext(ctx, s.bind(query+" ORDER BY received_at DESC,event_id DESC,epoch DESC LIMIT 51"), args...)
	if err != nil {
		return nil, "", err
	}
	defer rows.Close()
	out := []ConsentReceiptSummary{}
	for rows.Next() {
		if len(out) == 50 {
			return out, c.encode(), nil
		}
		var raw string
		var r consent.Receipt
		if err = rows.Scan(&raw, &c.At, &c.Event, &c.Epoch); err != nil {
			return nil, "", err
		}
		if len(raw) > consent.MaxPolicyBytes+consent.MaxSubmissionBytes+4096 || json.Unmarshal([]byte(raw), &r) != nil {
			return nil, "", ErrInvalid
		}
		out = append(out, ConsentReceiptSummary{r.ID, r.Submission.EventID, r.Policy.Version, r.Policy.Epoch, r.Submission.Choices, r.Submission.Locale, r.ReceivedAt, r.ExpiresAt, r.Submission.Region, r.Submission.PrivacySignals, r.Submission.Restrictions})
	}
	return out, "", rows.Err()
}
