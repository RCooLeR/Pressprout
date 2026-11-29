package templates

import (
	"embed"
	json "encoding/json/v2"
	"fmt"
	"io/fs"
	"strings"
)

// TestVersion names the template version recorded with a test message: the
// notification whose text was tested, or "mail.test" for a transport test.
func TestVersion(notification string) string {
	if notification == "" {
		return TestAction
	}
	return notification + ".test"
}

// catalogText is one entry of a built-in catalog: a notification's subject and body, or the
// test message ("mail.test") with its subject prefix.
type catalogText struct {
	Prefix  string `json:"prefix,omitempty"`
	Subject string `json:"subject"`
	Body    string `json:"body"`
}

type testText struct{ prefix, subject, body string }

//go:embed locales/*.json
var catalogFiles embed.FS

// builtInTranslations holds each language's built-in texts by notification key.
var builtInTranslations = mustLoadCatalogs()

func mustLoadCatalogs() map[string]map[string]catalogText {
	entries, err := fs.ReadDir(catalogFiles, "locales")
	if err != nil {
		panic(err)
	}
	catalogs := make(map[string]map[string]catalogText, len(entries))
	for _, entry := range entries {
		locale, ok := strings.CutSuffix(entry.Name(), ".json")
		if !ok || !ValidLocale(locale) || locale == "en" {
			panic(fmt.Sprintf("mail catalog %s must be named by a BCP 47 tag other than en", entry.Name()))
		}
		raw, err := catalogFiles.ReadFile("locales/" + entry.Name())
		if err != nil {
			panic(err)
		}
		var texts map[string]catalogText
		if err := json.Unmarshal(raw, &texts); err != nil {
			panic(fmt.Sprintf("mail catalog %s: %v", entry.Name(), err))
		}
		catalogs[locale] = texts
	}
	return catalogs
}

// englishTest is the test message in English; locales/<tag>.json translates it as "mail.test".
var englishTest = testText{"[Test]", "Pressprout test message", "This test message was sent from the publishing desk to check mail delivery. No action is needed."}

func testMessage(locale string) (prefix, subject, body string) {
	for _, candidate := range Candidates(locale) {
		if m, ok := builtInTranslations[candidate][TestAction]; ok && m.Subject != "" {
			return m.Prefix, m.Subject, m.Body
		}
	}
	return englishTest.prefix, englishTest.subject, englishTest.body
}

// TransportTest is the message that checks the transport without a template.
func TransportTest(locale string) Text {
	_, subject, body := testMessage(locale)
	return Text{Subject: subject, Body: body}
}

// TestSubject marks the subject of a template test so the reader can tell it
// from a real notification; its sample values do not work.
func TestSubject(locale, subject string) string {
	prefix, _, _ := testMessage(locale)
	return clipBytes(prefix+" "+subject, maxSubjectBytes)
}
