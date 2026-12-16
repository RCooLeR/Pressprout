package storage

import (
	"context"
	"encoding/json"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
	"golang.org/x/text/unicode/norm"
)

const staffNameKey = "staff_name"

// The search value keeps matching consistent across database collations.
type staffName struct {
	Name   string `json:"name"`
	Search string `json:"search"`
}

func ValidStaffName(name string) bool {
	return portableText(name) && utf8.RuneCountInString(name) <= 128 && strings.IndexFunc(name, unicode.IsControl) < 0
}

func foldStaffName(name string) string {
	return strings.ToLower(norm.NFC.String(name))
}

type StaffNameStatus struct {
	Version     int64  `json:"version"`
	DisplayName string `json:"display_name"`
}

func (s *Store) StaffDisplayName(ctx context.Context, site, user uuid.UUID) (StaffNameStatus, error) {
	version, raw, err := s.userPreferences(ctx, site, user, staffNameKey)
	if err != nil || version == 0 {
		return StaffNameStatus{}, err
	}
	var stored staffName
	if err := json.Unmarshal(raw, &stored); err != nil {
		return StaffNameStatus{}, err
	}
	return StaffNameStatus{version, stored.Name}, nil
}

func (s *Store) SaveStaffDisplayName(ctx context.Context, site, user uuid.UUID, expected int64, name string) (StaffNameStatus, error) {
	name = strings.TrimSpace(name)
	if !ValidStaffName(name) {
		return StaffNameStatus{}, ErrInvalid
	}
	raw, err := json.Marshal(staffName{Name: name, Search: foldStaffName(name)})
	if err != nil {
		return StaffNameStatus{}, err
	}
	version, err := s.saveUserPreferences(ctx, site, user, staffNameKey, expected, raw, func(data []byte) ([]byte, error) {
		var stored staffName
		if err := json.Unmarshal(data, &stored); err != nil {
			return nil, err
		}
		return json.Marshal(stored)
	})
	if err != nil {
		return StaffNameStatus{}, err
	}
	return StaffNameStatus{version, name}, nil
}
