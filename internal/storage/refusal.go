package storage

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

const maxRefusalReasonBytes = 512

// RefusalReason returns the words that a refusal adds to ErrInvalid or
// ErrConflict, as in fmt.Errorf("%w: the main garden cannot be closed", ErrInvalid).
// Such words are written for whoever sent the request: they describe the input
// or the state in its way, and never another account's data. It is empty for
// an error without such words, for example a bare ErrInvalid.
func RefusalReason(err error) string {
	if err == nil {
		return ""
	}
	text := err.Error()
	for _, kind := range []error{ErrInvalid, ErrConflict} {
		reason, ok := strings.CutPrefix(text, kind.Error()+": ")
		if ok && reason != "" && len(reason) <= maxRefusalReasonBytes && utf8.ValidString(reason) && strings.IndexFunc(reason, unicode.IsControl) < 0 {
			return reason
		}
	}
	return ""
}

// termsUnavailable refuses a choice of terms. It does not tell a term of
// another garden or language from one that does not exist.
func termsUnavailable(reason string) error {
	return &FieldValidationError{FieldKey: "term_ids", Reason: reason}
}
