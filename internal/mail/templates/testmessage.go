package templates

// TestVersion names the template version recorded with a test message: the
// notification whose text was tested, or "mail.test" for a transport test.
func TestVersion(notification string) string {
	if notification == "" {
		return TestAction
	}
	return notification + ".test"
}

var testMessages = map[string]struct{ prefix, subject, body string }{
	"en": {"[Test]", "Pressprout test message", "This test message was sent from the publishing desk to check mail delivery. No action is needed."},
	"uk": {"[Тест]", "Тестовий лист Pressprout", "Цей тестовий лист надіслано з видавничої панелі, щоб перевірити доставку пошти. Нічого робити не потрібно."},
	"pl": {"[Test]", "Wiadomość testowa Pressprout", "Ta wiadomość testowa została wysłana z panelu redakcyjnego, aby sprawdzić dostarczanie poczty. Nie musisz nic robić."},
}

func testMessage(locale string) (prefix, subject, body string) {
	for _, candidate := range Candidates(locale) {
		if m, ok := testMessages[candidate]; ok {
			return m.prefix, m.subject, m.body
		}
	}
	m := testMessages["en"]
	return m.prefix, m.subject, m.body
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
