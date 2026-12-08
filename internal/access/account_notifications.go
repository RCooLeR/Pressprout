package access

import (
	"context"
	"strings"

	"github.com/RCooLeR/Pressprout/internal/storage"
)

// SaveNotifications stores the holder's notification choices. A new
// notification address takes the current password, as every other change of
// where the account's mail goes does; clearing it does not, because
// notifications then go to the confirmed recovery address.
func (s *Service) SaveNotifications(ctx context.Context, p Principal, password, client string, expected int64,
	prefs storage.AccountNotifications) (storage.UserPreferencesStatus[storage.AccountNotifications], error) {
	if err := storage.ValidateAccountNotifications(prefs); err != nil {
		return storage.UserPreferencesStatus[storage.AccountNotifications]{}, err
	}
	current, err := s.store.AccountNotificationsOf(ctx, p.SiteID, p.UserID)
	if err != nil {
		return storage.UserPreferencesStatus[storage.AccountNotifications]{}, err
	}
	if prefs.Email != "" && !strings.EqualFold(prefs.Email, current.Preferences.Email) {
		if _, err := s.verifyHolder(ctx, p, password, client); err != nil {
			return storage.UserPreferencesStatus[storage.AccountNotifications]{}, err
		}
	}
	return s.store.SaveAccountNotifications(ctx, p.SiteID, p.UserID, expected, prefs)
}
