package importer

import (
	"bytes"
	json "encoding/json/v2"
	"errors"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

// WordPressAuthorMappings binds an exact WXR creator login to an existing
// destination author. A non-nil map opts into explicit attribution.
type WordPressAuthorMappings map[string]uuid.UUID

func (m *WordPressAuthorMappings) UnmarshalJSON(raw []byte) error {
	if bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return errors.New("authors must be a JSON object")
	}
	var values map[string]uuid.UUID
	if err := json.Unmarshal(raw, &values); err != nil {
		return errors.New("authors must map source creator logins to destination UUIDs")
	}
	*m = values
	return nil
}

func validWordPressCreator(login string) bool {
	return login != "" && len(login) <= 240 && utf8.ValidString(login) && strings.TrimSpace(login) == login &&
		strings.IndexFunc(login, unicode.IsControl) == -1
}

func validateWordPressAuthors(authors WordPressAuthorMappings) error {
	for login, id := range authors {
		if !validWordPressCreator(login) || id == uuid.Nil {
			return errors.New("authors requires exact source creator logins and nonzero destination author UUIDs")
		}
	}
	return nil
}

const wordPressDateLayout = "2006-01-02 15:04:05"

type wordPressSourceState uint8

const (
	wordPressSourceMissing wordPressSourceState = iota
	wordPressSourceValid
	wordPressSourceInvalid
)

func wordPressCreatorState(item sourceItem) wordPressSourceState {
	switch {
	case item.authorAmbiguous:
		return wordPressSourceInvalid
	case strings.TrimSpace(item.Author) == "":
		return wordPressSourceMissing
	case !validWordPressCreator(item.Author):
		return wordPressSourceInvalid
	default:
		return wordPressSourceValid
	}
}

func wordPressHistoricalDate(item sourceItem) (time.Time, wordPressSourceState) {
	if item.publicationDateAmbiguous {
		return time.Time{}, wordPressSourceInvalid
	}
	raw := item.PublishedAt
	if strings.TrimSpace(raw) == "" || raw == "0000-00-00 00:00:00" {
		return time.Time{}, wordPressSourceMissing
	}
	// WXR exports the MySQL UTC datetime without a zone or fractional
	// seconds. Match its exact shape and the portable database year range.
	date, err := time.Parse(wordPressDateLayout, raw)
	if err != nil || date.Year() < 1000 || date.Format(wordPressDateLayout) != raw {
		return time.Time{}, wordPressSourceInvalid
	}
	return date, wordPressSourceValid
}

func wordPressModifiedDate(item sourceItem) time.Time {
	raw := strings.TrimSpace(item.ModifiedAt)
	if raw == "" || raw == "0000-00-00 00:00:00" {
		return time.Time{}
	}
	date, err := time.Parse(wordPressDateLayout, raw)
	if err != nil || date.Year() < 1000 || date.Format(wordPressDateLayout) != raw {
		return time.Time{}
	}
	return date.UTC()
}

type WordPressAttributionInventory struct {
	CreatorsPresent        int `json:"creators_present"`
	CreatorsMissing        int `json:"creators_missing"`
	CreatorsInvalid        int `json:"creators_invalid"`
	HistoricalDatesPresent int `json:"historical_dates_present"`
	HistoricalDatesMissing int `json:"historical_dates_missing"`
	HistoricalDatesInvalid int `json:"historical_dates_invalid"`
}

type WordPressAttributionReport struct {
	AuthorMappingsRequested      int     `json:"author_mappings_requested"`
	HistoricalDatesRequested     int     `json:"historical_dates_requested"`
	HistoricalDateFallbacks      int     `json:"historical_date_fallbacks"`
	MissingCreators              int     `json:"missing_creators"`
	InvalidCreators              int     `json:"invalid_creators"`
	UnmappedCreators             int     `json:"unmapped_creators"`
	InvalidHistoricalDates       int     `json:"invalid_historical_dates"`
	HistoricalPublicationHeld    int     `json:"historical_publication_held"`
	HistoricalPublicationHeldIDs []int64 `json:"historical_publication_held_ids,omitempty"`
}

func (a *WordPressAttributionInventory) record(item sourceItem) {
	switch wordPressCreatorState(item) {
	case wordPressSourceMissing:
		a.CreatorsMissing++
	case wordPressSourceInvalid:
		a.CreatorsInvalid++
	case wordPressSourceValid:
		a.CreatorsPresent++
	}
	if item.Status == "publish" {
		_, state := wordPressHistoricalDate(item)
		switch state {
		case wordPressSourceMissing:
			a.HistoricalDatesMissing++
		case wordPressSourceInvalid:
			a.HistoricalDatesInvalid++
		case wordPressSourceValid:
			a.HistoricalDatesPresent++
		}
	}
}

func (a *WordPressAttributionReport) resolve(item sourceItem, authors WordPressAuthorMappings) (storage.WordPressAttribution, string, bool) {
	var resolved storage.WordPressAttribution
	issue := ""
	if authors != nil {
		switch wordPressCreatorState(item) {
		case wordPressSourceMissing:
			a.MissingCreators++
			issue = "source creator login is missing from the WXR item"
		case wordPressSourceInvalid:
			a.InvalidCreators++
			issue = "source creator login is invalid or ambiguous"
		case wordPressSourceValid:
			resolved.AuthorID = authors[item.Author]
			if resolved.AuthorID == uuid.Nil {
				a.UnmappedCreators++
				issue = "source creator has no explicit destination author mapping"
			}
		}
	}
	badDate := false
	if item.Status == "publish" {
		date, state := wordPressHistoricalDate(item)
		switch state {
		case wordPressSourceMissing:
			a.HistoricalDateFallbacks++
		case wordPressSourceInvalid:
			a.InvalidHistoricalDates++
			badDate = true
		case wordPressSourceValid:
			resolved.PublishedAt = date
		}
	}
	return resolved, issue, badDate
}
