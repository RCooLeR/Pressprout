package content

import (
	"strings"
	"testing"
)

func TestValidNavigationClass(t *testing.T) {
	for _, class := range []string{"", "menu-cta", "menu-cta is-highlighted", "_private -dash wp-block-a1"} {
		if !ValidNavigationClass(class) {
			t.Errorf("rejected %q", class)
		}
	}
	for _, class := range []string{" menu", "menu ", "a  b", "1st", "a:hover", `x"y`, "dup dup", "a\tb", strings.Repeat("a", 65),
		strings.TrimSpace(strings.Repeat("abcdefghij ", 15))} {
		if ValidNavigationClass(class) {
			t.Errorf("accepted %q", class)
		}
	}
}
