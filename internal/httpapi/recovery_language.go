package httpapi

import "pressprout/internal/i18n"

func recoveryLanguage(values []string) string {
	return i18n.NegotiateLocale(values, []string{"en", "uk", "pl"}, "en")
}

// The locale is negotiated for each mail at the point where the reader
// requests it. The mail worker only delivers the immutable queued copy.
type recoveryMessage struct {
	requestSubject, intro, instructions string
	changeSubject, changeBody           string
}

var recoveryMessages = map[string]recoveryMessage{
	"en": {
		requestSubject: "Reset your Pressprout password",
		intro:          "Someone requested a password reset for your Pressprout account. Open this link within 30 minutes to choose a new password.",
		instructions:   "If you did not request a reset, you can ignore this email.",
		changeSubject:  "Your Pressprout password was changed",
		changeBody:     "Your Pressprout password was reset and your previous sessions were signed out. If you did not make this change, contact your site operator.",
	},
	"uk": {
		requestSubject: "Відновлення пароля Pressprout",
		intro:          "Хтось надіслав запит на відновлення пароля для вашого облікового запису Pressprout. Відкрийте посилання протягом 30 хвилин, щоб установити новий пароль.",
		instructions:   "Якщо ви не надсилали запиту на відновлення, проігноруйте цей лист.",
		changeSubject:  "Пароль Pressprout змінено",
		changeBody:     "Ваш пароль Pressprout змінено, а попередні сеанси завершено. Якщо ви не змінювали пароль, зверніться до оператора сайту.",
	},
	"pl": {
		requestSubject: "Ustaw nowe hasło do Pressprout",
		intro:          "Otrzymaliśmy prośbę o zmianę hasła do Twojego konta w Pressprout. Otwórz ten link w ciągu 30 minut, aby ustawić nowe hasło.",
		instructions:   "Jeśli ta prośba nie pochodzi od Ciebie, możesz zignorować tę wiadomość.",
		changeSubject:  "Hasło do Pressprout zostało zmienione",
		changeBody:     "Hasło do Twojego konta w Pressprout zostało zmienione. Wszystkie wcześniejsze sesje zostały zakończone. Jeśli ta zmiana nie pochodzi od Ciebie, skontaktuj się z administratorem witryny.",
	},
}
