// Package templates holds the notifications Pressprout sends by mail, their
// built-in texts in each desk language and the renderer for texts a site
// operator edits. A template has no logic: a placeholder such as
// {{reset_link}} names one variable of its notification, and the renderer
// inserts the value as text. Nothing from a template is ever executed.
package templates

import (
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/language"
)

// Notification keys are the initiating actions recorded with each queued message.
const (
	PasswordReset   = "account.password_reset"
	PasswordChanged = "account.password_changed"
	// AuthenticatorReset tells an account that an operator turned off its authenticator.
	AuthenticatorReset = "account.authenticator_reset"
	// RecoveryEmailConfirm asks a new recovery address to confirm itself.
	RecoveryEmailConfirm = "account.recovery_email_confirm"
	// RecoveryEmailChanged tells the previous recovery address that it no longer recovers the account.
	RecoveryEmailChanged = "account.recovery_email_changed"
	// NewDeviceSignIn tells an account that it signed in from a browser it had not used before.
	NewDeviceSignIn = "account.new_device_sign_in"
	// ReviewRequested asks a reviewer to look at a draft.
	ReviewRequested = "review.requested"
	// ContentPublished tells an article's owner that someone else published it.
	ContentPublished = "content.published"
	// SiteUserCreated, SiteRoleChanged and SiteAuthenticatorReset go to the
	// site's administration address.
	SiteUserCreated        = "site.user_created"
	SiteRoleChanged        = "site.role_changed"
	SiteAuthenticatorReset = "site.authenticator_reset"
	FormSubmission         = "form.submit"
	// TestAction marks a test message an operator sent to their own address.
	TestAction = "mail.test"
)

// Audiences name who receives a notification.
const (
	// AudienceRecovery is the account's confirmed recovery address.
	AudienceRecovery = "recovery"
	// AudiencePendingAddress is a recovery address that still has to confirm itself.
	AudiencePendingAddress = "pending-address"
	// AudiencePreviousAddress is the recovery address an account just replaced or removed.
	AudiencePreviousAddress = "previous-address"
	// AudienceAccount is the account's notification address, or its recovery
	// address when it has none. The account can turn these notifications off.
	AudienceAccount = "account"
	// AudienceSite is the site's administration address (General settings).
	AudienceSite = "site"
	// AudienceForm is the address a form's notification action names.
	AudienceForm = "form"
)

// Limits for operator-edited texts. A rendered body stays far below the
// queue's limit even after a password reset body is sealed.
const (
	MaxSubjectRunes = 200
	MaxBodyRunes    = 10000
	MaxBodyBytes    = 16 << 10
	maxValueRunes   = 200
	maxSubjectBytes = 500
)

// Variable is a value a notification supplies to its template.
type Variable struct {
	Name string `json:"name"`
	// Required variables must appear in the message body.
	Required bool `json:"required,omitempty"`
	// BodyOnly values are secret: the subject is stored unencrypted, the body
	// of a password reset is sealed.
	BodyOnly bool `json:"body_only,omitempty"`
	// Sample is the value previews and test messages use.
	Sample string `json:"sample"`
}

// Text is a subject and a plain-text body.
type Text struct {
	Subject string `json:"subject"`
	Body    string `json:"body"`
}

// Notification is one kind of message the system sends.
type Notification struct {
	Key       string     `json:"key"`
	Variables []Variable `json:"variables"`
	// Audience names who receives it (one of the Audience constants).
	Audience string `json:"audience"`
	// Optional notifications can be turned off per account on the profile.
	// They are on until the account turns them off.
	Optional bool `json:"optional,omitempty"`
	// legacy is the template version recorded for the built-in text.
	legacy  string
	builtIn map[string]Text
}

var catalog = []Notification{
	{
		Key: PasswordReset, legacy: PasswordReset + ".v1", Audience: AudienceRecovery,
		Variables: []Variable{
			{Name: "reset_link", Required: true, BodyOnly: true, Sample: "https://desk.example.org/admin/#reset-password=sample-link-for-preview"},
			{Name: "expires_minutes", Sample: "30"},
		},
		builtIn: map[string]Text{
			"en": {"Reset your Pressprout password", "Someone requested a password reset for your Pressprout account. Open this link within 30 minutes to choose a new password.\n\n{{reset_link}}\n\nIf you did not request a reset, you can ignore this email."},
			"uk": {"Відновлення пароля Pressprout", "Хтось надіслав запит на відновлення пароля для вашого облікового запису Pressprout. Відкрийте посилання протягом 30 хвилин, щоб установити новий пароль.\n\n{{reset_link}}\n\nЯкщо ви не надсилали запиту на відновлення, проігноруйте цей лист."},
			"pl": {"Ustaw nowe hasło do Pressprout", "Otrzymaliśmy prośbę o zmianę hasła do Twojego konta w Pressprout. Otwórz ten link w ciągu 30 minut, aby ustawić nowe hasło.\n\n{{reset_link}}\n\nJeśli ta prośba nie pochodzi od Ciebie, możesz zignorować tę wiadomość."},
		},
	},
	{
		Key: PasswordChanged, legacy: PasswordChanged + ".v1", Audience: AudienceRecovery, Variables: []Variable{},
		builtIn: map[string]Text{
			"en": {"Your Pressprout password was changed", "Your Pressprout password was reset and your previous sessions were signed out. If you did not make this change, contact your site operator."},
			"uk": {"Пароль Pressprout змінено", "Ваш пароль Pressprout змінено, а попередні сеанси завершено. Якщо ви не змінювали пароль, зверніться до оператора сайту."},
			"pl": {"Hasło do Pressprout zostało zmienione", "Hasło do Twojego konta w Pressprout zostało zmienione. Wszystkie wcześniejsze sesje zostały zakończone. Jeśli ta zmiana nie pochodzi od Ciebie, skontaktuj się z administratorem witryny."},
		},
	},
	{
		Key: AuthenticatorReset, legacy: AuthenticatorReset + ".v1", Audience: AudienceRecovery,
		Variables: []Variable{{Name: "username", Sample: "journal-editor"}},
		builtIn: map[string]Text{
			"en": {"Your Pressprout authenticator was turned off", "A site administrator turned off the authenticator app for your Pressprout account {{username}} and signed out all of its sessions. Sign in with your password, then set up an authenticator again on your profile.\n\nIf you did not ask for this, contact your site operator."},
			"uk": {"Автентифікатор Pressprout вимкнено", "Адміністратор сайту вимкнув застосунок-автентифікатор для вашого облікового запису Pressprout {{username}} і завершив усі його сеанси. Увійдіть із паролем і знову налаштуйте автентифікатор у своєму профілі.\n\nЯкщо ви про це не просили, зверніться до оператора сайту."},
			"pl": {"Aplikacja uwierzytelniająca w Pressprout została wyłączona", "Administrator witryny wyłączył aplikację uwierzytelniającą dla Twojego konta {{username}} w Pressprout i zakończył wszystkie jego sesje. Zaloguj się hasłem, a następnie ponownie skonfiguruj aplikację w swoim profilu.\n\nJeśli ta zmiana nie pochodzi od Ciebie, skontaktuj się z administratorem witryny."},
		},
	},
	{
		Key: RecoveryEmailConfirm, legacy: RecoveryEmailConfirm + ".v1", Audience: AudiencePendingAddress,
		Variables: []Variable{
			{Name: "confirm_link", Required: true, BodyOnly: true, Sample: "https://desk.example.org/admin/#confirm-recovery-email=sample-link-for-preview"},
			{Name: "expires_hours", Sample: "24"},
		},
		builtIn: map[string]Text{
			"en": {"Confirm your Pressprout recovery address", "Someone asked to use this address to recover a Pressprout account. Open this link within {{expires_hours}} hours to confirm it.\n\n{{confirm_link}}\n\nIf you did not ask for this, you can ignore this email. The address will not be used."},
			"uk": {"Підтвердьте адресу відновлення Pressprout", "Хтось хоче використовувати цю адресу для відновлення облікового запису Pressprout. Відкрийте посилання протягом {{expires_hours}} год, щоб підтвердити її.\n\n{{confirm_link}}\n\nЯкщо ви про це не просили, проігноруйте цей лист. Адресу не буде використано."},
			"pl": {"Potwierdź adres odzyskiwania konta w Pressprout", "Ktoś chce używać tego adresu do odzyskiwania konta w Pressprout. Otwórz ten link w ciągu {{expires_hours}} godz., aby go potwierdzić.\n\n{{confirm_link}}\n\nJeśli ta prośba nie pochodzi od Ciebie, możesz zignorować tę wiadomość. Adres nie zostanie użyty."},
		},
	},
	{
		Key: RecoveryEmailChanged, legacy: RecoveryEmailChanged + ".v1", Audience: AudiencePreviousAddress,
		Variables: []Variable{{Name: "username", Sample: "journal-editor"}},
		builtIn: map[string]Text{
			"en": {"Your Pressprout recovery address changed", "This address no longer recovers the Pressprout account {{username}}: the account's recovery address was changed or removed. Password reset links will not be sent here any more.\n\nIf you did not make this change, contact your site operator."},
			"uk": {"Адресу відновлення Pressprout змінено", "Ця адреса більше не відновлює обліковий запис Pressprout {{username}}: адресу відновлення облікового запису змінено або вилучено. Посилання для відновлення пароля сюди більше не надходитимуть.\n\nЯкщо ви не робили цієї зміни, зверніться до оператора сайту."},
			"pl": {"Adres odzyskiwania konta w Pressprout został zmieniony", "Ten adres nie służy już do odzyskiwania konta {{username}} w Pressprout: adres odzyskiwania został zmieniony lub usunięty. Linki do zmiany hasła nie będą tu już wysyłane.\n\nJeśli ta zmiana nie pochodzi od Ciebie, skontaktuj się z administratorem witryny."},
		},
	},
	{
		Key: NewDeviceSignIn, legacy: NewDeviceSignIn + ".v1", Audience: AudienceAccount, Optional: true,
		Variables: []Variable{
			{Name: "username", Sample: "journal-editor"},
			{Name: "signed_in_at", Sample: "2026-11-29 09:41 UTC"},
			{Name: "ip_address", Sample: "203.0.113.24"},
			{Name: "browser", Sample: "Firefox on Linux"},
		},
		builtIn: map[string]Text{
			"en": {"New sign-in to your Pressprout account", "Your Pressprout account {{username}} signed in from a browser it had not used before.\n\nTime: {{signed_in_at}}\nAddress: {{ip_address}}\nBrowser: {{browser}}\n\nIf this was you, there is nothing to do. If not, change your password now, sign out your other sessions on your profile and tell your site operator."},
			"uk": {"Новий вхід до облікового запису Pressprout", "У ваш обліковий запис Pressprout {{username}} увійшли з браузера, який раніше не використовувався.\n\nЧас: {{signed_in_at}}\nАдреса: {{ip_address}}\nБраузер: {{browser}}\n\nЯкщо це були ви, нічого робити не потрібно. Якщо ні, негайно змініть пароль, завершіть інші сеанси у своєму профілі та повідомте оператора сайту."},
			"pl": {"Nowe logowanie do konta w Pressprout", "Na Twoje konto {{username}} w Pressprout zalogowano się z przeglądarki, która nie była wcześniej używana.\n\nCzas: {{signed_in_at}}\nAdres: {{ip_address}}\nPrzeglądarka: {{browser}}\n\nJeśli to Ty, nic nie musisz robić. Jeśli nie, od razu zmień hasło, zakończ pozostałe sesje w swoim profilu i powiadom administratora witryny."},
		},
	},
	{
		Key: ReviewRequested, legacy: ReviewRequested + ".v1", Audience: AudienceAccount, Optional: true,
		Variables: []Variable{
			{Name: "requester", Sample: "staff-writer"},
			{Name: "title", Sample: "Seed library opens on Saturday"},
			{Name: "locale", Sample: "en"},
			{Name: "review_link", Sample: "https://desk.example.org/admin/articles/019ac000-0000-7000-8000-00000000a0a0"},
		},
		builtIn: map[string]Text{
			"en": {"Review requested: {{title}}", "{{requester}} asked for a review of \"{{title}}\" ({{locale}}).\n\nOpen the draft in the desk:\n{{review_link}}"},
			"uk": {"Запит на рецензію: {{title}}", "{{requester}} просить переглянути «{{title}}» ({{locale}}).\n\nВідкрийте чернетку на робочому столі:\n{{review_link}}"},
			"pl": {"Prośba o recenzję: {{title}}", "{{requester}} prosi o recenzję „{{title}}” ({{locale}}).\n\nOtwórz szkic w panelu:\n{{review_link}}"},
		},
	},
	{
		Key: ContentPublished, legacy: ContentPublished + ".v1", Audience: AudienceAccount, Optional: true,
		Variables: []Variable{
			{Name: "publisher", Sample: "managing-editor"},
			{Name: "title", Sample: "Seed library opens on Saturday"},
			{Name: "locale", Sample: "en"},
			{Name: "path", Sample: "/en/news/seed-library"},
			{Name: "article_link", Sample: "https://desk.example.org/admin/articles/019ac000-0000-7000-8000-00000000a0a0"},
		},
		builtIn: map[string]Text{
			"en": {"Published: {{title}}", "{{publisher}} published your article \"{{title}}\" ({{locale}}) at {{path}}.\n\nOpen it in the desk:\n{{article_link}}"},
			"uk": {"Опубліковано: {{title}}", "{{publisher}} опублікував(-ла) вашу статтю «{{title}}» ({{locale}}) за адресою {{path}}.\n\nВідкрийте її на робочому столі:\n{{article_link}}"},
			"pl": {"Opublikowano: {{title}}", "{{publisher}} opublikował(a) Twój artykuł „{{title}}” ({{locale}}) pod adresem {{path}}.\n\nOtwórz go w panelu:\n{{article_link}}"},
		},
	},
	{
		Key: SiteUserCreated, legacy: SiteUserCreated + ".v1", Audience: AudienceSite,
		Variables: []Variable{
			{Name: "username", Sample: "staff-writer"},
			{Name: "role", Sample: "editor"},
			{Name: "actor", Sample: "site-owner"},
		},
		builtIn: map[string]Text{
			"en": {"New Pressprout account: {{username}}", "{{actor}} added the account {{username}} with the role {{role}}."},
			"uk": {"Новий обліковий запис Pressprout: {{username}}", "{{actor}} додав(-ла) обліковий запис {{username}} з роллю {{role}}."},
			"pl": {"Nowe konto w Pressprout: {{username}}", "{{actor}} dodał(a) konto {{username}} z rolą {{role}}."},
		},
	},
	{
		Key: SiteRoleChanged, legacy: SiteRoleChanged + ".v1", Audience: AudienceSite,
		Variables: []Variable{
			{Name: "username", Sample: "staff-writer"},
			{Name: "previous_role", Sample: "editor"},
			{Name: "role", Sample: "publisher"},
			{Name: "actor", Sample: "site-owner"},
		},
		builtIn: map[string]Text{
			"en": {"Role changed for {{username}}", "{{actor}} changed the role of {{username}} from {{previous_role}} to {{role}}. The account's sessions were signed out."},
			"uk": {"Роль {{username}} змінено", "{{actor}} змінив(-ла) роль {{username}} з {{previous_role}} на {{role}}. Сеанси облікового запису завершено."},
			"pl": {"Zmieniono rolę konta {{username}}", "{{actor}} zmienił(a) rolę konta {{username}} z {{previous_role}} na {{role}}. Sesje konta zostały zakończone."},
		},
	},
	{
		Key: SiteAuthenticatorReset, legacy: SiteAuthenticatorReset + ".v1", Audience: AudienceSite,
		Variables: []Variable{
			{Name: "username", Sample: "staff-writer"},
			{Name: "actor", Sample: "site-owner"},
		},
		builtIn: map[string]Text{
			"en": {"Authenticator turned off for {{username}}", "{{actor}} turned off the authenticator app of {{username}} and signed out all of its sessions."},
			"uk": {"Автентифікатор {{username}} вимкнено", "{{actor}} вимкнув(-ла) застосунок-автентифікатор {{username}} і завершив(-ла) усі його сеанси."},
			"pl": {"Wyłączono aplikację uwierzytelniającą konta {{username}}", "{{actor}} wyłączył(a) aplikację uwierzytelniającą konta {{username}} i zakończył(a) wszystkie jego sesje."},
		},
	},
	{
		Key: FormSubmission, legacy: "public-form.v1", Audience: AudienceForm,
		Variables: []Variable{
			{Name: "form_title", Sample: "Seed library request"},
			{Name: "receipt_id", Sample: "019ac000-0000-7000-8000-00000000f0f0"},
		},
		// Form notifications were English for every form language until sites
		// could store their own text; other languages fall back to it.
		builtIn: map[string]Text{
			"en": {"New form submission", "A new submission was received for {{form_title}}. Receipt {{receipt_id}}"},
		},
	},
}

// Notifications lists every notification in a stable order.
func Notifications() []Notification {
	return slices.Clone(catalog)
}

// Lookup finds a notification by key.
func Lookup(key string) (Notification, bool) {
	for _, n := range catalog {
		if n.Key == key {
			return n, true
		}
	}
	return Notification{}, false
}

// Optional lists the notifications an account can turn off, in catalog order.
func Optional() []Notification {
	var optional []Notification
	for _, n := range catalog {
		if n.Optional {
			optional = append(optional, n)
		}
	}
	return optional
}

// CommandLineActor names the actor of a change made with the pressprout
// command, which has no account. It is a product name, so it reads the same in
// every language.
const CommandLineActor = "pressprout CLI"

// BuiltIn returns the built-in text for exactly this locale.
func (n Notification) BuiltIn(locale string) (Text, bool) {
	text, ok := n.builtIn[locale]
	return text, ok
}

// BuiltInLocales lists the locales with a built-in text, sorted.
func (n Notification) BuiltInLocales() []string {
	locales := make([]string, 0, len(n.builtIn))
	for locale := range n.builtIn {
		locales = append(locales, locale)
	}
	slices.Sort(locales)
	return locales
}

// Variable finds one of the notification's variables.
func (n Notification) Variable(name string) (Variable, bool) {
	for _, v := range n.Variables {
		if v.Name == name {
			return v, true
		}
	}
	return Variable{}, false
}

// Samples returns every variable's sample value.
func (n Notification) Samples() map[string]string {
	values := make(map[string]string, len(n.Variables))
	for _, v := range n.Variables {
		values[v.Name] = v.Sample
	}
	return values
}

// ValidLocale reports whether a locale is a well-formed BCP 47 tag of at most 35 bytes.
func ValidLocale(locale string) bool {
	if locale == "" || len(locale) > 35 || strings.ContainsFunc(locale, func(r rune) bool { return r > unicode.MaxASCII || unicode.IsSpace(r) }) {
		return false
	}
	tag, err := language.Parse(locale)
	return err == nil && tag != language.Und
}

// Candidates lists the locales whose texts a message in this locale may use,
// most specific first: the locale, its base language, then English.
func Candidates(locale string) []string {
	candidates := []string{locale}
	if tag, err := language.Parse(locale); err == nil {
		if base, confidence := tag.Base(); confidence != language.No && base.String() != locale {
			candidates = append(candidates, base.String())
		}
	}
	if !slices.Contains(candidates, "en") {
		candidates = append(candidates, "en")
	}
	return candidates
}

// Stored is a site's saved text for one locale.
type Stored struct {
	Text
	Version int64
}

// Resolved is the text chosen for one message.
type Resolved struct {
	Text
	// Locale is the locale of the chosen text, which can differ from the message's.
	Locale string
	// TemplateVersion is recorded with the queued message: the legacy name of
	// a built-in text, or "<notification>.site-v<version>" for a site's text.
	TemplateVersion string
	Site            bool
}

// Resolve picks the text for a message: for each candidate locale, the site's
// text first, then the built-in one.
func (n Notification) Resolve(locale string, stored map[string]Stored) Resolved {
	for _, candidate := range Candidates(locale) {
		if text, ok := stored[candidate]; ok {
			return Resolved{Text: text.Text, Locale: candidate, TemplateVersion: SiteVersion(n.Key, text.Version), Site: true}
		}
		if text, ok := n.builtIn[candidate]; ok {
			return Resolved{Text: text, Locale: candidate, TemplateVersion: n.legacy}
		}
	}
	// Every notification has an English built-in text.
	return Resolved{Text: n.builtIn["en"], Locale: "en", TemplateVersion: n.legacy}
}

// SiteVersion names a site's stored template version in the mail queue.
func SiteVersion(notification string, version int64) string {
	return notification + ".site-v" + strconv.FormatInt(version, 10)
}

// Problem explains why a text cannot be saved. Code is one of
// "required", "too-long", "multiple-lines", "invalid-text",
// "malformed-placeholder", "unknown-variable", "variable-not-allowed" and
// "missing-variable".
type Problem struct {
	Field    string `json:"field"`
	Code     string `json:"code"`
	Variable string `json:"variable,omitempty"`
}

// NormalizeBody turns CRLF and lone CR line breaks into LF.
func NormalizeBody(body string) string {
	return strings.ReplaceAll(strings.ReplaceAll(body, "\r\n", "\n"), "\r", "\n")
}

// Validate checks a text against the notification's variables and limits.
func (n Notification) Validate(t Text) []Problem {
	var problems []Problem
	switch {
	case strings.TrimSpace(t.Subject) == "":
		problems = append(problems, Problem{Field: "subject", Code: "required"})
	case !utf8.ValidString(t.Subject) || strings.ContainsRune(t.Subject, 0):
		problems = append(problems, Problem{Field: "subject", Code: "invalid-text"})
	case strings.ContainsFunc(t.Subject, unicode.IsControl):
		problems = append(problems, Problem{Field: "subject", Code: "multiple-lines"})
	case utf8.RuneCountInString(t.Subject) > MaxSubjectRunes:
		problems = append(problems, Problem{Field: "subject", Code: "too-long"})
	}
	switch {
	case strings.TrimSpace(t.Body) == "":
		problems = append(problems, Problem{Field: "body", Code: "required"})
	case !utf8.ValidString(t.Body) || strings.ContainsFunc(t.Body, func(r rune) bool {
		return unicode.IsControl(r) && r != '\n' && r != '\t'
	}):
		problems = append(problems, Problem{Field: "body", Code: "invalid-text"})
	case len(t.Body) > MaxBodyBytes || utf8.RuneCountInString(t.Body) > MaxBodyRunes:
		problems = append(problems, Problem{Field: "body", Code: "too-long"})
	}
	used := map[string]bool{}
	for _, field := range []struct{ name, text string }{{"subject", t.Subject}, {"body", t.Body}} {
		for _, piece := range parse(field.text) {
			switch {
			case piece.malformed:
				problems = append(problems, Problem{Field: field.name, Code: "malformed-placeholder"})
			case piece.variable == "":
			default:
				v, ok := n.Variable(piece.variable)
				switch {
				case !ok:
					problems = append(problems, Problem{Field: field.name, Code: "unknown-variable", Variable: piece.variable})
				case v.BodyOnly && field.name == "subject":
					problems = append(problems, Problem{Field: field.name, Code: "variable-not-allowed", Variable: piece.variable})
				case field.name == "body":
					used[piece.variable] = true
				}
			}
		}
	}
	for _, v := range n.Variables {
		if v.Required && !used[v.Name] {
			problems = append(problems, Problem{Field: "body", Code: "missing-variable", Variable: v.Name})
		}
	}
	return dedupe(problems)
}

func dedupe(problems []Problem) []Problem {
	out := problems[:0]
	for _, p := range problems {
		if !slices.Contains(out, p) {
			out = append(out, p)
		}
	}
	return out
}

// Render fills a valid text with values. Subject values are flattened to one
// line; body values keep only line breaks and tabs among control characters.
// A missing value renders as an empty string.
func (n Notification) Render(t Text, values map[string]string) (subject, body string) {
	var s, b strings.Builder
	for _, piece := range parse(t.Subject) {
		if piece.variable == "" {
			s.WriteString(piece.text)
			continue
		}
		s.WriteString(subjectValue(values[piece.variable]))
	}
	for _, piece := range parse(t.Body) {
		if piece.variable == "" {
			b.WriteString(piece.text)
			continue
		}
		b.WriteString(bodyValue(values[piece.variable]))
	}
	return clipBytes(strings.TrimSpace(s.String()), maxSubjectBytes), b.String()
}

func subjectValue(value string) string {
	value = strings.ToValidUTF8(value, "")
	value = strings.Join(strings.FieldsFunc(value, func(r rune) bool { return unicode.IsControl(r) || unicode.IsSpace(r) }), " ")
	if utf8.RuneCountInString(value) > maxValueRunes {
		value = string([]rune(value)[:maxValueRunes-1]) + "…"
	}
	return value
}

func bodyValue(value string) string {
	value = NormalizeBody(strings.ToValidUTF8(value, ""))
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) && r != '\n' && r != '\t' {
			return -1
		}
		return r
	}, value)
}

func clipBytes(value string, limit int) string {
	if len(value) <= limit {
		return value
	}
	cut := limit
	for cut > 0 && !utf8.RuneStart(value[cut]) {
		cut--
	}
	return value[:cut]
}

type piece struct {
	text, variable string
	malformed      bool
}

// parse splits a text into literal pieces and placeholders. A placeholder is
// "{{", optional spaces, a lower-case name, optional spaces and "}}". Any
// other "{{" is malformed and kept as literal text.
func parse(text string) []piece {
	var pieces []piece
	for {
		open := strings.Index(text, "{{")
		if open < 0 {
			if text != "" {
				pieces = append(pieces, piece{text: text})
			}
			return pieces
		}
		if open > 0 {
			pieces = append(pieces, piece{text: text[:open]})
		}
		rest := text[open+2:]
		end := strings.Index(rest, "}}")
		name := ""
		if end >= 0 {
			name = strings.TrimSpace(rest[:end])
		}
		if end < 0 || !validName(name) {
			pieces = append(pieces, piece{text: "{{", malformed: true})
			text = rest
			continue
		}
		pieces = append(pieces, piece{variable: name})
		text = rest[end+2:]
	}
}

func validName(name string) bool {
	if name == "" || len(name) > 32 || name[0] < 'a' || name[0] > 'z' {
		return false
	}
	for _, c := range name {
		if (c < 'a' || c > 'z') && (c < '0' || c > '9') && c != '_' {
			return false
		}
	}
	return true
}
