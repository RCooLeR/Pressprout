package i18n

// RTL reports whether a locale uses a right-to-left script, including regional
// tags and explicit script overrides such as az-Arab and ar-Latn.
func RTL(locale string) bool {
	tag, err := ParseLocale(locale)
	if err != nil {
		return false
	}
	script, _ := tag.Script()
	switch script.String() {
	case "Arab", "Hebr", "Thaa", "Nkoo", "Adlm", "Rohg", "Syrc", "Mand", "Samr":
		return true
	default:
		return false
	}
}
