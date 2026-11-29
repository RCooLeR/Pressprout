package content

import (
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// Default general settings. A site that never saved its General settings
// shows UTC dates as 2026-11-28 and times as 14:05, weeks start on Monday.
const (
	DefaultTimeZone   = "UTC"
	DefaultDateFormat = "Y-m-d"
	DefaultTimeFormat = "H:i"
	DefaultWeekStart  = 1
	// MaxDateFormatRunes bounds a custom date or time format.
	MaxDateFormatRunes = 64
)

// SiteDates formats public dates in the site's time zone with the date and
// time formats chosen under General settings. Themes call its methods, for
// example {{$.Dates.Date .PublishedAt}}. The zero value formats in UTC with the
// default formats. Feeds, sitemaps and machine-readable attributes keep UTC.
type SiteDates struct {
	// TimeZone is the IANA name of the site's time zone.
	TimeZone string
	// DateFormat and TimeFormat use the WordPress format letters listed in
	// docs/themes-and-modules.md, for example "j F Y" or "H:i".
	DateFormat, TimeFormat string
	// WeekStart is the first day of a calendar week: 0 Sunday to 6 Saturday.
	WeekStart int
	// Locale chooses month and weekday names (Ukrainian, Polish or English).
	Locale   string
	location *time.Location
}

// NewSiteDates checks the settings and loads the time zone. An empty value
// takes its default.
func NewSiteDates(timeZone, dateFormat, timeFormat string, weekStart int) (SiteDates, bool) {
	dates := SiteDates{TimeZone: timeZone, DateFormat: dateFormat, TimeFormat: timeFormat, WeekStart: weekStart}
	if dates.TimeZone == "" {
		dates.TimeZone = DefaultTimeZone
	}
	if dates.DateFormat == "" {
		dates.DateFormat = DefaultDateFormat
	}
	if dates.TimeFormat == "" {
		dates.TimeFormat = DefaultTimeFormat
	}
	location, ok := LoadTimeZone(dates.TimeZone)
	if !ok || !ValidDateFormat(dates.DateFormat) || !ValidDateFormat(dates.TimeFormat) || weekStart < 0 || weekStart > 6 {
		return SiteDates{}, false
	}
	dates.location = location
	return dates, true
}

// LoadTimeZone accepts an IANA zone name such as Europe/Kyiv or UTC. The
// server's own "Local" zone is not a site setting.
func LoadTimeZone(name string) (*time.Location, bool) {
	if name == "" || len(name) > 64 || name == "Local" || strings.ContainsAny(name, `\ `) || strings.HasPrefix(name, "/") {
		return nil, false
	}
	location, err := time.LoadLocation(name)
	return location, err == nil
}

// ForLocale returns a copy that names months and weekdays in locale.
func (d SiteDates) ForLocale(locale string) SiteDates {
	d.Locale = locale
	return d
}

// Location is the site's time zone; UTC for the zero value.
func (d SiteDates) Location() *time.Location {
	if d.location == nil {
		if location, ok := LoadTimeZone(d.TimeZone); ok {
			return location
		}
		return time.UTC
	}
	return d.location
}

// Local returns t in the site's time zone, for a theme's own Go layout.
func (d SiteDates) Local(t time.Time) time.Time { return t.In(d.Location()) }

// Date formats t with the site's date format.
func (d SiteDates) Date(t time.Time) string {
	return FormatDate(d.Local(t), orDefault(d.DateFormat, DefaultDateFormat), d.Locale)
}

// Time formats t with the site's time format.
func (d SiteDates) Time(t time.Time) string {
	return FormatDate(d.Local(t), orDefault(d.TimeFormat, DefaultTimeFormat), d.Locale)
}

// DateTime joins the date and the time with a space.
func (d SiteDates) DateTime(t time.Time) string { return d.Date(t) + " " + d.Time(t) }

// Zone is the abbreviation of the site's time zone at t, such as EET or UTC.
func (d SiteDates) Zone(t time.Time) string {
	name, _ := d.Local(t).Zone()
	return name
}

// Format formats t in the site's time zone with an explicit format string.
func (d SiteDates) Format(t time.Time, format string) string {
	if !ValidDateFormat(format) {
		return ""
	}
	return FormatDate(d.Local(t), format, d.Locale)
}

func orDefault(value, fallback string) string {
	if value == "" {
		return fallback
	}
	return value
}

const dateFormatLetters = "djmnYyFMDlSNHGhgisaATPO"

// ValidDateFormat accepts one line of at most 64 characters with at least one
// format letter. A backslash makes the next character literal.
func ValidDateFormat(format string) bool {
	if format == "" || !utf8.ValidString(format) || utf8.RuneCountInString(format) > MaxDateFormatRunes {
		return false
	}
	letters := 0
	escaped := false
	for _, r := range format {
		if unicode.IsControl(r) || r == '\u2028' || r == '\u2029' {
			return false
		}
		switch {
		case escaped:
			escaped = false
		case r == '\\':
			escaped = true
		case strings.ContainsRune(dateFormatLetters, r):
			letters++
		}
	}
	return !escaped && letters > 0
}

// FormatDate formats t (already in the wanted zone) with WordPress format
// letters: d j m n Y y F M D l S N for dates and H G h g i s a A T P O for
// times. Month and weekday names follow locale; in Ukrainian and Polish a
// full month name after the day uses the genitive ("28 листопада 2026").
func FormatDate(t time.Time, format, locale string) string {
	names := dateNamesFor(locale)
	genitive := false
	var out strings.Builder
	escaped := false
	for _, r := range format {
		if escaped {
			out.WriteRune(r)
			escaped = false
			continue
		}
		switch r {
		case '\\':
			escaped = true
		case 'd':
			out.WriteString(twoDigits(t.Day()))
			genitive = true
		case 'j':
			out.WriteString(strconv.Itoa(t.Day()))
			genitive = true
		case 'm':
			out.WriteString(twoDigits(int(t.Month())))
		case 'n':
			out.WriteString(strconv.Itoa(int(t.Month())))
		case 'Y':
			out.WriteString(strconv.Itoa(t.Year()))
		case 'y':
			out.WriteString(twoDigits(t.Year() % 100))
		case 'F':
			if genitive && names.monthsGenitive != nil {
				out.WriteString(names.monthsGenitive[t.Month()-1])
			} else {
				out.WriteString(names.months[t.Month()-1])
			}
		case 'M':
			out.WriteString(names.shortMonths[t.Month()-1])
		case 'D':
			out.WriteString(names.shortDays[t.Weekday()])
		case 'l':
			out.WriteString(names.days[t.Weekday()])
		case 'S':
			if names.english {
				out.WriteString(englishOrdinal(t.Day()))
			}
		case 'N':
			out.WriteString(strconv.Itoa((int(t.Weekday())+6)%7 + 1))
		case 'H':
			out.WriteString(twoDigits(t.Hour()))
		case 'G':
			out.WriteString(strconv.Itoa(t.Hour()))
		case 'h':
			out.WriteString(twoDigits(twelveHour(t.Hour())))
		case 'g':
			out.WriteString(strconv.Itoa(twelveHour(t.Hour())))
		case 'i':
			out.WriteString(twoDigits(t.Minute()))
		case 's':
			out.WriteString(twoDigits(t.Second()))
		case 'a':
			out.WriteString(t.Format("pm"))
		case 'A':
			out.WriteString(t.Format("PM"))
		case 'T':
			name, _ := t.Zone()
			out.WriteString(name)
		case 'P':
			out.WriteString(t.Format("-07:00"))
		case 'O':
			out.WriteString(t.Format("-0700"))
		default:
			out.WriteRune(r)
		}
	}
	return out.String()
}

func twoDigits(n int) string {
	if n < 10 {
		return "0" + strconv.Itoa(n)
	}
	return strconv.Itoa(n)
}

func twelveHour(hour int) int {
	if hour%12 == 0 {
		return 12
	}
	return hour % 12
}

func englishOrdinal(day int) string {
	if day%100 >= 11 && day%100 <= 13 {
		return "th"
	}
	switch day % 10 {
	case 1:
		return "st"
	case 2:
		return "nd"
	case 3:
		return "rd"
	}
	return "th"
}

type dateNames struct {
	months, monthsGenitive, shortMonths []string
	days, shortDays                     []string
	english                             bool
}

func dateNamesFor(locale string) dateNames {
	language, _, _ := strings.Cut(strings.ToLower(locale), "-")
	switch language {
	case "uk":
		return ukrainianDateNames
	case "pl":
		return polishDateNames
	}
	return englishDateNames
}

var englishDateNames = dateNames{
	months:      []string{"January", "February", "March", "April", "May", "June", "July", "August", "September", "October", "November", "December"},
	shortMonths: []string{"Jan", "Feb", "Mar", "Apr", "May", "Jun", "Jul", "Aug", "Sep", "Oct", "Nov", "Dec"},
	days:        []string{"Sunday", "Monday", "Tuesday", "Wednesday", "Thursday", "Friday", "Saturday"},
	shortDays:   []string{"Sun", "Mon", "Tue", "Wed", "Thu", "Fri", "Sat"},
	english:     true,
}

var ukrainianDateNames = dateNames{
	months:         []string{"січень", "лютий", "березень", "квітень", "травень", "червень", "липень", "серпень", "вересень", "жовтень", "листопад", "грудень"},
	monthsGenitive: []string{"січня", "лютого", "березня", "квітня", "травня", "червня", "липня", "серпня", "вересня", "жовтня", "листопада", "грудня"},
	shortMonths:    []string{"січ.", "лют.", "бер.", "квіт.", "трав.", "черв.", "лип.", "серп.", "вер.", "жовт.", "лист.", "груд."},
	days:           []string{"неділя", "понеділок", "вівторок", "середа", "четвер", "пʼятниця", "субота"},
	shortDays:      []string{"нд", "пн", "вт", "ср", "чт", "пт", "сб"},
}

var polishDateNames = dateNames{
	months:         []string{"styczeń", "luty", "marzec", "kwiecień", "maj", "czerwiec", "lipiec", "sierpień", "wrzesień", "październik", "listopad", "grudzień"},
	monthsGenitive: []string{"stycznia", "lutego", "marca", "kwietnia", "maja", "czerwca", "lipca", "sierpnia", "września", "października", "listopada", "grudnia"},
	shortMonths:    []string{"sty", "lut", "mar", "kwi", "maj", "cze", "lip", "sie", "wrz", "paź", "lis", "gru"},
	days:           []string{"niedziela", "poniedziałek", "wtorek", "środa", "czwartek", "piątek", "sobota"},
	shortDays:      []string{"niedz.", "pon.", "wt.", "śr.", "czw.", "pt.", "sob."},
}
