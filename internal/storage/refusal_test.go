package storage

import (
	"errors"
	"fmt"
	"strings"
	"testing"
)

func TestRefusalReason(t *testing.T) {
	for _, test := range []struct {
		err  error
		want string
	}{
		{nil, ""},
		{ErrInvalid, ""},
		{ErrConflict, ""},
		{errors.New("connect to 10.0.0.1: refused"), ""},
		{fmt.Errorf("save the garden: %w", ErrInvalid), ""},
		{fmt.Errorf("%w: the main garden cannot be closed", ErrInvalid), "the main garden cannot be closed"},
		{fmt.Errorf("%w: garden still contains forms", ErrConflict), "garden still contains forms"},
		{&PathError{"another page uses /a", ErrConflict}, "another page uses /a"},
		{fmt.Errorf("%w: two\nlines", ErrInvalid), ""},
		{fmt.Errorf("%w: %s", ErrInvalid, strings.Repeat("x", maxRefusalReasonBytes+1)), ""},
	} {
		if got := RefusalReason(test.err); got != test.want {
			t.Errorf("RefusalReason(%v) = %q, want %q", test.err, got, test.want)
		}
	}
}
