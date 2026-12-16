package templates

import (
	"maps"
	"slices"
	"strings"
	"testing"
)

func TestBuiltInCatalogsCoverEveryNotification(t *testing.T) {
	want := strings.Fields("en ar bg cs da de el es fa fi fr he hr hu id it ja ko nb nl pl pt ro sk sv th tr uk vi zh")
	if got := Locales(); !slices.Equal(got, want) {
		t.Fatalf("catalog locales %v, want %v", got, want)
	}
	placeholders := func(text string) map[string]int {
		used := map[string]int{}
		for _, piece := range parse(text) {
			if piece.variable != "" {
				used[piece.variable]++
			}
		}
		return used
	}
	for _, locale := range want {
		t.Run(locale, func(t *testing.T) {
			if locale != "en" && len(builtInTranslations[locale]) != len(catalog)+1 {
				t.Fatalf("catalog has %d entries, want %d", len(builtInTranslations[locale]), len(catalog)+1)
			}
			for _, n := range Notifications() {
				text, ok := n.BuiltIn(locale)
				if !ok {
					t.Fatalf("missing %s", n.Key)
				}
				if problems := n.Validate(text); len(problems) != 0 {
					t.Fatalf("%s invalid: %+v", n.Key, problems)
				}
				if !maps.Equal(placeholders(text.Subject), placeholders(n.english.Subject)) ||
					!maps.Equal(placeholders(text.Body), placeholders(n.english.Body)) {
					t.Fatalf("%s placeholders differ from English", n.Key)
				}
				if locale != "en" && (text.Subject == n.english.Subject || text.Body == n.english.Body) {
					t.Fatalf("%s contains untranslated text", n.Key)
				}
				resolved := n.Resolve(locale+"-ZZ", nil)
				if resolved.Locale != locale || resolved.Text != text || resolved.Site {
					t.Fatalf("%s regional fallback: %+v", n.Key, resolved)
				}
				subject, body := n.Render(text, n.Samples())
				if subject == "" || body == "" || strings.Contains(subject+body, "{{") {
					t.Fatalf("%s did not render all placeholders", n.Key)
				}
			}
			prefix, subject, body := testMessage(locale)
			if prefix == "" || subject == "" || body == "" {
				t.Fatal("incomplete transport test message")
			}
			if locale != "en" && (subject == englishTest.subject || body == englishTest.body) {
				t.Fatal("untranslated transport test message")
			}
			if got := TransportTest(locale + "-ZZ"); got != (Text{Subject: subject, Body: body}) {
				t.Fatalf("regional transport test: %+v", got)
			}
			if got := TestSubject(locale+"-ZZ", "Sample"); got != prefix+" Sample" {
				t.Fatalf("regional test prefix: %q", got)
			}
		})
	}
}

func TestBuiltInTextsKeepTheReleasedMessages(t *testing.T) {
	reset, _ := Lookup(PasswordReset)
	for locale, intro := range map[string]string{
		"en": "Someone requested a password reset for your Pressprout account. Open this link within 30 minutes to choose a new password.",
		"uk": "Хтось надіслав запит на відновлення пароля для вашого облікового запису Pressprout. Відкрийте посилання протягом 30 хвилин, щоб установити новий пароль.",
		"pl": "Otrzymaliśmy prośbę o zmianę hasła do Twojego konta w Pressprout. Otwórz ten link w ciągu 30 minut, aby ustawić nowe hasło.",
	} {
		resolved := reset.Resolve(locale, nil)
		subject, body := reset.Render(resolved.Text, map[string]string{"reset_link": "https://desk.example/admin/#reset-password=t"})
		if resolved.TemplateVersion != "account.password_reset.v1" || resolved.Site || subject == "" ||
			!strings.HasPrefix(body, intro+"\n\nhttps://desk.example/admin/#reset-password=t\n\n") {
			t.Fatalf("%s reset text changed: %q %q %+v", locale, subject, body, resolved)
		}
	}
	form, _ := Lookup(FormSubmission)
	resolved := form.Resolve("sw", nil)
	subject, body := form.Render(resolved.Text, map[string]string{"form_title": "Seeds", "receipt_id": "r-1"})
	if resolved.TemplateVersion != "public-form.v1" || resolved.Locale != "en" || subject != "New form submission" ||
		body != "A new submission was received for Seeds. Receipt r-1" {
		t.Fatalf("form text changed: %q %q %+v", subject, body, resolved)
	}
	for _, n := range Notifications() {
		if _, ok := n.BuiltIn("en"); !ok {
			t.Fatalf("%s has no English text", n.Key)
		}
		for _, locale := range n.BuiltInLocales() {
			text, _ := n.BuiltIn(locale)
			if problems := n.Validate(text); len(problems) != 0 {
				t.Fatalf("%s %s built-in text is invalid: %+v", n.Key, locale, problems)
			}
		}
	}
}

func TestResolvePrefersTheSiteTextPerCandidate(t *testing.T) {
	changed, _ := Lookup(PasswordChanged)
	stored := map[string]Stored{
		"en": {Text: Text{Subject: "Site en", Body: "Body en"}, Version: 4},
		"de": {Text: Text{Subject: "Site de", Body: "Body de"}, Version: 2},
	}
	for _, test := range []struct{ locale, subject, locale2, version string }{
		{"de", "Site de", "de", "account.password_changed.site-v2"},
		{"de-AT", "Site de", "de", "account.password_changed.site-v2"},
		{"uk", "Пароль Pressprout змінено", "uk", "account.password_changed.v1"},
		{"fr", "Votre mot de passe Pressprout a été modifié", "fr", "account.password_changed.v1"},
		{"sw", "Site en", "en", "account.password_changed.site-v4"},
	} {
		got := changed.Resolve(test.locale, stored)
		if got.Subject != test.subject || got.Locale != test.locale2 || got.TemplateVersion != test.version {
			t.Fatalf("%s resolved to %+v", test.locale, got)
		}
	}
	if got := Candidates("uk-UA"); !slices.Equal(got, []string{"uk-UA", "uk", "en"}) {
		t.Fatalf("candidates %v", got)
	}
	if got := Candidates("en"); !slices.Equal(got, []string{"en"}) {
		t.Fatalf("candidates %v", got)
	}
}

func TestValidateRejectsUnsafeOrIncompleteTexts(t *testing.T) {
	reset, _ := Lookup(PasswordReset)
	ok := Text{Subject: "Reset", Body: "Open {{ reset_link }} within {{expires_minutes}} minutes."}
	if problems := reset.Validate(ok); len(problems) != 0 {
		t.Fatalf("valid text rejected: %+v", problems)
	}
	for _, test := range []struct {
		text Text
		want Problem
	}{
		{Text{Subject: " ", Body: "{{reset_link}}"}, Problem{Field: "subject", Code: "required"}},
		{Text{Subject: "Two\nlines", Body: "{{reset_link}}"}, Problem{Field: "subject", Code: "multiple-lines"}},
		{Text{Subject: strings.Repeat("я", MaxSubjectRunes+1), Body: "{{reset_link}}"}, Problem{Field: "subject", Code: "too-long"}},
		{Text{Subject: "Link {{reset_link}}", Body: "{{reset_link}}"}, Problem{Field: "subject", Code: "variable-not-allowed", Variable: "reset_link"}},
		{Text{Subject: "Reset", Body: "No link"}, Problem{Field: "body", Code: "missing-variable", Variable: "reset_link"}},
		{Text{Subject: "Reset", Body: "{{reset_link}} {{password}}"}, Problem{Field: "body", Code: "unknown-variable", Variable: "password"}},
		{Text{Subject: "Reset", Body: "{{reset_link}} {{ .Site }}"}, Problem{Field: "body", Code: "malformed-placeholder"}},
		{Text{Subject: "Reset", Body: "{{reset_link}} {{template \"x\"}}"}, Problem{Field: "body", Code: "malformed-placeholder"}},
		{Text{Subject: "Reset", Body: "{{reset_link"}, Problem{Field: "body", Code: "malformed-placeholder"}},
		{Text{Subject: "Reset", Body: "{{reset_link}}\x00"}, Problem{Field: "body", Code: "invalid-text"}},
		{Text{Subject: "Reset", Body: "{{reset_link}}" + strings.Repeat("x", MaxBodyBytes)}, Problem{Field: "body", Code: "too-long"}},
	} {
		if problems := reset.Validate(test.text); !slices.Contains(problems, test.want) {
			t.Fatalf("%q: problems %+v, want %+v", test.text, problems, test.want)
		}
	}
}

func TestRenderInsertsValuesAsText(t *testing.T) {
	form, _ := Lookup(FormSubmission)
	text := Text{Subject: "New: {{form_title}}", Body: "Form {{form_title}}\n{{receipt_id}} {{unknown}}"}
	subject, body := form.Render(text, map[string]string{
		"form_title": "Seeds\r\nBcc: someone@example.org {{receipt_id}} <b>",
		"receipt_id": "r\x07-1",
	})
	if subject != "New: Seeds Bcc: someone@example.org {{receipt_id}} <b>" {
		t.Fatalf("subject %q", subject)
	}
	if body != "Form Seeds\nBcc: someone@example.org {{receipt_id}} <b>\nr-1 " {
		t.Fatalf("body %q", body)
	}
	long, _ := form.Render(Text{Subject: "{{form_title}}", Body: "x"}, map[string]string{"form_title": strings.Repeat("я", 400)})
	if len([]rune(long)) != maxValueRunes || !strings.HasSuffix(long, "…") {
		t.Fatalf("long subject value not clipped: %d", len([]rune(long)))
	}
}

func TestHTMLEscapesEverythingAndLinksWebAddresses(t *testing.T) {
	got := HTML("Hello <script>alert(1)</script> & \"you\"\nline two\n\n\nOpen https://desk.example/a?b=1&c=<x>. Or javascript:alert(1)", "uk")
	for _, want := range []string{
		`<html lang="uk">`,
		`<p style="margin:0 0 14px">Hello &lt;script&gt;alert(1)&lt;/script&gt; &amp; &#34;you&#34;<br>line two</p>`,
		`<a href="https://desk.example/a?b=1&amp;c=" style="color:#276b43">https://desk.example/a?b=1&amp;c=</a>&lt;x&gt;.`,
		`Or javascript:alert(1)</p>`,
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("HTML lacks %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "<script>") || strings.Count(got, "<a ") != 1 {
		t.Fatalf("HTML not escaped:\n%s", got)
	}
	if got := HTML("x", `en"><script>`); !strings.Contains(got, `lang="en"`) {
		t.Fatalf("invalid locale reached the document: %s", got)
	}
}

func TestTestMessagesAreMarked(t *testing.T) {
	if got := TestSubject("uk", "Відновлення"); got != "[Тест] Відновлення" {
		t.Fatalf("subject %q", got)
	}
	if got := TransportTest("pl-PL"); got.Subject != "Wiadomość testowa Pressprout" {
		t.Fatalf("transport test %+v", got)
	}
	if TestVersion("") != TestAction || TestVersion(PasswordReset) != "account.password_reset.test" {
		t.Fatal("test versions")
	}
}

func TestEveryNotificationNamesItsAudience(t *testing.T) {
	audiences := map[string]bool{AudienceRecovery: true, AudiencePendingAddress: true, AudiencePreviousAddress: true,
		AudienceAccount: true, AudienceSite: true, AudienceForm: true}
	for _, n := range Notifications() {
		if !audiences[n.Audience] {
			t.Fatalf("%s has no known audience: %q", n.Key, n.Audience)
		}
		if n.Optional != (n.Audience == AudienceAccount) {
			t.Fatalf("%s: only account notifications can be turned off", n.Key)
		}
	}
	optional := Optional()
	if len(optional) != 4 || optional[0].Key != NewDeviceSignIn || optional[1].Key != ReviewRequested || optional[2].Key != ReviewDecided || optional[3].Key != ContentPublished {
		t.Fatalf("optional notifications: %+v", optional)
	}
}

func TestHTMLDirection(t *testing.T) {
	for _, locale := range []string{"ar", "fa-IR", "he"} {
		if got := HTML("Message", locale); !strings.Contains(got, `<html lang="`+locale+`" dir="rtl">`) {
			t.Errorf("%s mail lacks RTL direction: %s", locale, got)
		}
	}
}
