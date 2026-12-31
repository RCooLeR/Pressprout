package storage

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/mail/templates"
)

// Notifications are queued in the same transaction as the change they
// report, so a committed change always has its message and a rolled back one
// never does. They are sent from the site's notification sender
// (MailSettings); until a site saves one, none is queued. Each message is
// rendered from the site's template for the recipient's language, or the
// built-in text.

// NotificationPreferencesKey stores AccountNotifications as a user preference.
const NotificationPreferencesKey = "notifications"

// AccountNotifications are one account's notification choices. Email is the
// notification address; without one, notifications go to the account's
// recovery address. Locale is the language of the account's notifications
// (the desk language the account saved them in). Off lists the optional
// notifications the account turned off; the others are on.
type AccountNotifications struct {
	Email  string   `json:"email,omitempty"`
	Locale string   `json:"locale,omitempty"`
	Off    []string `json:"off,omitempty"`
}

// defaultNotificationLocale is the language of a notification when nothing
// names one. Built-in texts exist in English for every notification.
const defaultNotificationLocale = "en"

func (p AccountNotifications) DeliveryLocale() string {
	if p.Locale == "" {
		return defaultNotificationLocale
	}
	return p.Locale
}

func validNotificationLocale(locale string) bool {
	return templates.ValidLocale(locale)
}

// ValidateAccountNotifications checks the document the profile saves.
func ValidateAccountNotifications(p AccountNotifications) error {
	if p.Email != "" && !ValidMailAddress(p.Email) {
		return fmt.Errorf("%w: the notification address is one plain address such as name@example.org", ErrInvalid)
	}
	if p.Locale != "" && !validNotificationLocale(p.Locale) {
		return fmt.Errorf("%w: the notification language is a language tag such as en or uk", ErrInvalid)
	}
	seen := map[string]bool{}
	for _, key := range p.Off {
		n, ok := templates.Lookup(key)
		if !ok || !n.Optional || seen[key] {
			return fmt.Errorf("%w: only optional notifications can be turned off, each once", ErrInvalid)
		}
		seen[key] = true
	}
	return nil
}

// canonicalNotifications orders Off like the catalog, so an unchanged save
// keeps its version however the desk ordered the list.
func canonicalNotifications(p AccountNotifications) AccountNotifications {
	off := make([]string, 0, len(p.Off))
	for _, n := range templates.Optional() {
		if slices.Contains(p.Off, n.Key) {
			off = append(off, n.Key)
		}
	}
	if len(off) == 0 {
		off = nil
	}
	p.Off = off
	return p
}

// Wants reports whether the account receives an optional notification.
func (p AccountNotifications) Wants(key string) bool {
	return !slices.Contains(p.Off, key)
}

func decodeAccountNotifications(raw []byte) (AccountNotifications, error) {
	var p AccountNotifications
	if len(raw) > maxUserPreferencesBytes || json.Unmarshal(raw, &p) != nil {
		return AccountNotifications{}, fmt.Errorf("%w: malformed retained notification preferences", ErrInvalid)
	}
	return p, ValidateAccountNotifications(p)
}

// AccountNotificationsOf reads one account's notification choices.
func (s *Store) AccountNotificationsOf(ctx context.Context, site, user uuid.UUID) (UserPreferencesStatus[AccountNotifications], error) {
	version, raw, err := s.userPreferences(ctx, site, user, NotificationPreferencesKey)
	if err != nil || version == 0 {
		return UserPreferencesStatus[AccountNotifications]{}, err
	}
	p, err := decodeAccountNotifications(raw)
	return UserPreferencesStatus[AccountNotifications]{Version: version, Preferences: p}, err
}

// SaveAccountNotifications replaces one account's choices when expected is
// the stored version (zero before the first save). The caller has checked the
// holder's password when the address changes.
func (s *Store) SaveAccountNotifications(ctx context.Context, site, user uuid.UUID, expected int64, p AccountNotifications) (UserPreferencesStatus[AccountNotifications], error) {
	if err := ValidateAccountNotifications(p); err != nil {
		return UserPreferencesStatus[AccountNotifications]{}, err
	}
	p = canonicalNotifications(p)
	raw, err := json.Marshal(p)
	if err != nil {
		return UserPreferencesStatus[AccountNotifications]{}, err
	}
	version, err := s.saveUserPreferences(ctx, site, user, NotificationPreferencesKey, expected, raw, func(stored []byte) ([]byte, error) {
		current, err := decodeAccountNotifications(stored)
		if err != nil {
			return nil, err
		}
		return json.Marshal(canonicalNotifications(current))
	})
	if err != nil {
		return UserPreferencesStatus[AccountNotifications]{}, err
	}
	return UserPreferencesStatus[AccountNotifications]{Version: version, Preferences: p}, nil
}

// notice is one notification about to be queued. Ref identifies the change
// it reports, so a retried transaction queues the same message once.
type notice struct {
	key    string
	ref    string
	values map[string]string
}

func (s *Store) accountNotificationsTx(ctx context.Context, tx *sql.Tx, site, user uuid.UUID) (AccountNotifications, error) {
	var raw []byte
	err := tx.QueryRowContext(ctx, s.bind(`SELECT preferences FROM site_user_preferences WHERE site_id=? AND user_id=? AND preference_key=?`),
		s.id(site), s.id(user), NotificationPreferencesKey).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return AccountNotifications{}, nil
	}
	if err != nil {
		return AccountNotifications{}, err
	}
	return decodeAccountNotifications(raw)
}

// notifyAccountTx queues an account notification when the site has a sender,
// the account is live, wants it and has an address to receive it.
func (s *Store) notifyAccountTx(ctx context.Context, tx *sql.Tx, site, user uuid.UUID, n notice) error {
	settings, err := s.mailSettingsTx(ctx, tx, site)
	if err != nil || settings.NotificationSender == "" {
		return err
	}
	prefs, err := s.accountNotificationsTx(ctx, tx, site, user)
	if err != nil {
		return err
	}
	if !prefs.Wants(n.key) {
		return nil
	}
	var recovery sql.NullString
	err = tx.QueryRowContext(ctx, s.bind(`SELECT r.email FROM site_users u
		LEFT JOIN site_user_recovery r ON r.site_id=u.site_id AND r.user_id=u.user_id
		WHERE u.site_id=? AND u.user_id=? AND u.username IS NOT NULL AND u.erased_at IS NULL`), s.id(site), s.id(user)).Scan(&recovery)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	to := prefs.Email
	if to == "" {
		to = recovery.String
	}
	locale := prefs.DeliveryLocale()
	n.ref += ":" + user.String()
	return s.queueNoticeTx(ctx, tx, site, settings, to, locale, n)
}

// notifySiteTx queues a notification to the site's administration address.
func (s *Store) notifySiteTx(ctx context.Context, tx *sql.Tx, site uuid.UUID, n notice) error {
	settings, err := s.mailSettingsTx(ctx, tx, site)
	if err != nil || settings.NotificationSender == "" {
		return err
	}
	general, err := scanSiteGeneral(tx.QueryRowContext(ctx, s.bind(readSiteGeneral), s.id(site)))
	if err != nil || general.AdminEmail == "" {
		return err
	}
	return s.queueNoticeTx(ctx, tx, site, settings, general.AdminEmail, settings.Locale, n)
}

// notifyAddressTx queues a notification to one address outside the
// account's preferences, such as a recovery address that was just replaced.
func (s *Store) notifyAddressTx(ctx context.Context, tx *sql.Tx, site, user uuid.UUID, to string, n notice) error {
	settings, err := s.mailSettingsTx(ctx, tx, site)
	if err != nil || settings.NotificationSender == "" || to == "" {
		return err
	}
	prefs, err := s.accountNotificationsTx(ctx, tx, site, user)
	if err != nil {
		return err
	}
	locale := prefs.DeliveryLocale()
	return s.queueNoticeTx(ctx, tx, site, settings, to, locale, n)
}

func (s *Store) queueNoticeTx(ctx context.Context, tx *sql.Tx, site uuid.UUID, settings MailSettings, to, locale string, n notice) error {
	notification, ok := templates.Lookup(n.key)
	if !ok || !ValidMailAddress(to) {
		return nil
	}
	if !validNotificationLocale(locale) {
		locale = defaultNotificationLocale
	}
	stored, err := s.mailTemplatesFor(ctx, tx, site, n.key, templates.Candidates(locale))
	if err != nil {
		return err
	}
	resolved := notification.Resolve(locale, stored)
	subject, body := notification.Render(resolved.Text, n.values)
	if strings.TrimSpace(body) == "" {
		return nil
	}
	ref := sha256.Sum256([]byte(n.ref))
	_, err = s.enqueueMailTx(ctx, tx, MailIntent{SiteID: site, Key: "notification:" + n.key + ":" + hex.EncodeToString(ref[:20]), From: settings.NotificationSender,
		To: to, Subject: subject, Body: body, Locale: locale, Template: resolved.TemplateVersion, Action: n.key})
	if errors.Is(err, ErrConflict) {
		// The same change was already reported with other values (a retried
		// request that read newer data); the first message stands.
		return nil
	}
	return err
}

// deskLink builds a desk address for a notification, or nothing when the
// site has no desk origin on record.
func deskLink(settings MailSettings, path string) string {
	if settings.DeskOrigin == "" {
		return ""
	}
	return settings.DeskOrigin + "/admin/" + path
}

// accountName reads an account's current username for a notification.
func (s *Store) accountName(ctx context.Context, tx *sql.Tx, site, user uuid.UUID) (string, error) {
	if user == uuid.Nil {
		return templates.CommandLineActor, nil
	}
	var name sql.NullString
	err := tx.QueryRowContext(ctx, s.bind(`SELECT username FROM site_users WHERE site_id=? AND user_id=?`), s.id(site), s.id(user)).Scan(&name)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return name.String, err
}

// roleName names a grant's role for a notification: a custom role's label,
// otherwise the built-in role ID.
func (s *Store) roleName(ctx context.Context, tx *sql.Tx, site uuid.UUID, role string) (string, error) {
	if !IsCustomRole(role) {
		return role, nil
	}
	var label string
	err := tx.QueryRowContext(ctx, s.bind(`SELECT label FROM site_roles WHERE site_id=? AND role_id=?`), s.id(site), role).Scan(&label)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && label == "") {
		return role, nil
	}
	return label, err
}

// notifyUserCreatedTx tells the administration address about a new account.
func (s *Store) notifyUserCreatedTx(ctx context.Context, tx *sql.Tx, site, actor, user uuid.UUID, username, role string) error {
	actorName, err := s.accountName(ctx, tx, site, actor)
	if err != nil {
		return err
	}
	roleLabel, err := s.roleName(ctx, tx, site, role)
	if err != nil {
		return err
	}
	return s.notifySiteTx(ctx, tx, site, notice{key: templates.SiteUserCreated, ref: user.String(),
		values: map[string]string{"username": username, "role": roleLabel, "actor": actorName}})
}

// notifyRoleChangedTx tells the administration address that an account's role changed.
func (s *Store) notifyRoleChangedTx(ctx context.Context, tx *sql.Tx, site, actor, user uuid.UUID, username, previous, role string, version int64) error {
	return s.notifyRoleChangedFromTx(ctx, tx, site, actor, user, username, previous, role, version, GrantActorOperator)
}

func (s *Store) notifyRoleChangedFromTx(ctx context.Context, tx *sql.Tx, site, actor, user uuid.UUID, username, previous, role string, version int64, source string) error {
	if previous == role {
		return nil
	}
	actorName, err := s.accountName(ctx, tx, site, actor)
	if err != nil {
		return err
	}
	if source == GrantActorOIDC {
		actorName = "OIDC identity provider"
	}
	from, err := s.roleName(ctx, tx, site, previous)
	if err != nil {
		return err
	}
	to, err := s.roleName(ctx, tx, site, role)
	if err != nil {
		return err
	}
	return s.notifySiteTx(ctx, tx, site, notice{key: templates.SiteRoleChanged, ref: fmt.Sprintf("%s:%d:%s", user, version, role),
		values: map[string]string{"username": username, "previous_role": from, "role": to, "actor": actorName}})
}

// notifyAuthenticatorResetTx tells the administration address that an
// account's authenticator was turned off by someone else.
func (s *Store) notifyAuthenticatorResetTx(ctx context.Context, tx *sql.Tx, site, actor, user uuid.UUID, ref string) error {
	actorName, err := s.accountName(ctx, tx, site, actor)
	if err != nil {
		return err
	}
	username, err := s.accountName(ctx, tx, site, user)
	if err != nil {
		return err
	}
	return s.notifySiteTx(ctx, tx, site, notice{key: templates.SiteAuthenticatorReset, ref: user.String() + ":" + ref,
		values: map[string]string{"username": username, "actor": actorName}})
}

// notifyRecoveryEmailChangedTx tells a recovery address that the account no
// longer uses it. It is not an optional notification: the previous address
// is how the holder learns that someone else changed it.
func (s *Store) notifyRecoveryEmailChangedTx(ctx context.Context, tx *sql.Tx, site, user uuid.UUID, previous, next string) error {
	if previous == "" || strings.EqualFold(previous, next) {
		return nil
	}
	username, err := s.accountName(ctx, tx, site, user)
	if err != nil {
		return err
	}
	now, err := s.outboxNow(ctx, tx)
	if err != nil {
		return err
	}
	return s.notifyAddressTx(ctx, tx, site, user, previous, notice{key: templates.RecoveryEmailChanged,
		ref: user.String() + ":" + now.Format(time.RFC3339Nano), values: map[string]string{"username": username}})
}

func (s *Store) notifyReviewDecidedTx(ctx context.Context, tx *sql.Tx, review EditorialReview) error {
	settings, err := s.mailSettingsTx(ctx, tx, review.SiteID)
	if err != nil || settings.NotificationSender == "" {
		return err
	}
	revision := fmt.Sprint(review.Revision)
	link := deskLink(settings, "articles/"+review.ContentID.String()+"?review="+revision+"#review-"+revision)
	return s.notifyAccountTx(ctx, tx, review.SiteID, review.RequesterID, notice{key: templates.ReviewDecided,
		ref: review.ID.String(), values: map[string]string{"title": review.Title, "revision": revision, "review_link": link}})
}

// notifyReviewRequestedTx asks the chosen reviewer, or every eligible
// reviewer when none was chosen (at most maxReviewNotices), to review a draft.
func (s *Store) notifyReviewRequestedTx(ctx context.Context, tx *sql.Tx, review EditorialReview, reviewer uuid.UUID) error {
	const maxReviewNotices = 20
	settings, err := s.mailSettingsTx(ctx, tx, review.SiteID)
	if err != nil || settings.NotificationSender == "" {
		return err
	}
	recipients := []uuid.UUID{}
	if reviewer != uuid.Nil {
		recipients = append(recipients, reviewer)
	} else {
		var gardenID, typeID uuid.UUID
		if err := tx.QueryRowContext(ctx, s.bind(`SELECT garden_id,type_id FROM content_items WHERE site_id=? AND content_id=?`),
			s.id(review.SiteID), s.id(review.ContentID)).Scan(&gardenID, &typeID); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return nil
			}
			return err
		}
		holds, holdArgs := s.userHasArticleGrantLitSQL("u", gardenID, review.Locale, typeID, review.ownerID, capReview, false, s.now().UTC())
		args := append([]any{s.id(review.SiteID), s.id(review.RequesterID), s.id(review.ownerID)}, holdArgs...)
		rows, err := tx.QueryContext(ctx, s.bind(`SELECT u.user_id FROM site_users u
			WHERE u.site_id=? AND u.user_id<>? AND u.user_id<>? AND u.username IS NOT NULL AND u.erased_at IS NULL
			  AND `+holds+` ORDER BY u.user_id LIMIT ?`), append(args, maxReviewNotices)...)
		if err != nil {
			return err
		}
		for rows.Next() {
			var id uuid.UUID
			if err = rows.Scan(&id); err != nil {
				rows.Close()
				return err
			}
			recipients = append(recipients, id)
		}
		if err = errors.Join(rows.Err(), rows.Close()); err != nil {
			return err
		}
	}
	values := map[string]string{"requester": review.RequesterUsername, "title": review.Title, "locale": review.Locale,
		"review_link": deskLink(settings, "articles/"+review.ContentID.String())}
	for _, id := range recipients {
		if err := s.notifyAccountTx(ctx, tx, review.SiteID, id, notice{key: templates.ReviewRequested,
			ref: fmt.Sprintf("%s:%d", review.ID, review.Version), values: values}); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) PublicationSubscription(ctx context.Context, site, article, user uuid.UUID) (bool, error) {
	var following bool
	err := s.db.QueryRowContext(ctx, s.bind(`SELECT EXISTS (SELECT 1 FROM publication_subscriptions
        WHERE site_id=? AND content_id=? AND user_id=?)`), s.id(site), s.id(article), s.id(user)).Scan(&following)
	return following, err
}

func (s *Store) SetPublicationSubscription(ctx context.Context, site, article, user uuid.UUID, following bool) error {
	query := "DELETE FROM publication_subscriptions WHERE site_id=? AND content_id=? AND user_id=?"
	if following {
		query = "INSERT INTO publication_subscriptions (site_id,content_id,user_id) VALUES (?,?,?)"
		if s.engine == PostgreSQL {
			query += " ON CONFLICT DO NOTHING"
		} else {
			query += " ON DUPLICATE KEY UPDATE user_id=user_id"
		}
	}
	return s.runWrite(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, s.bind(query), s.id(site), s.id(article), s.id(user))
		return err
	})
}

// Notify the owner and current draft readers who follow this article.
// Scheduled publication also notifies the person who scheduled it if eligible.
func (s *Store) notifyPublishedTx(ctx context.Context, tx *sql.Tx, item PublishedItem, actor uuid.UUID, always bool) error {
	site, article := s.id(item.SiteID), s.id(item.ContentID)
	readsPred, readsArgs := userHasArticleGrantSQL("u", "c.garden_id", "c.locale", "c.type_id", "c.owner_id", 0, true, s.now().UTC())
	qArgs := append([]any{site, article, site, article}, readsArgs...)
	rows, err := tx.QueryContext(ctx, s.bind(`SELECT owner_id FROM content_items WHERE site_id=? AND content_id=?
        UNION SELECT u.user_id FROM publication_subscriptions f
        JOIN content_items c ON c.site_id=f.site_id AND c.content_id=f.content_id
        JOIN site_users u ON u.site_id=f.site_id AND u.user_id=f.user_id
        WHERE f.site_id=? AND f.content_id=? AND u.username IS NOT NULL AND u.erased_at IS NULL
        AND `+readsPred), qArgs...)
	if err != nil {
		return err
	}
	var recipients []uuid.UUID
	for rows.Next() {
		var id uuid.NullUUID
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		if id.Valid && id.UUID != uuid.Nil && (always || id.UUID != actor) {
			recipients = append(recipients, id.UUID)
		}
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return err
	}
	if len(recipients) == 0 {
		return nil
	}
	settings, err := s.mailSettingsTx(ctx, tx, item.SiteID)
	if err != nil || settings.NotificationSender == "" {
		return err
	}
	publisher, err := s.accountName(ctx, tx, item.SiteID, actor)
	if err != nil {
		return err
	}
	n := notice{key: templates.ContentPublished,
		ref: fmt.Sprintf("%s:%d", item.ContentID, item.Generation),
		values: map[string]string{"publisher": publisher, "title": item.Title, "locale": item.Locale, "path": item.Path,
			"article_link": deskLink(settings, "articles/"+item.ContentID.String())}}
	for _, id := range recipients {
		if err := s.notifyAccountTx(ctx, tx, item.SiteID, id, n); err != nil {
			return err
		}
	}
	return nil
}
