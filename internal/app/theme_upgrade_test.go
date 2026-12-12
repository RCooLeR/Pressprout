package app

import (
	"strings"
	"testing"

	"github.com/RCooLeR/Pressprout/internal/storage"
	"github.com/RCooLeR/Pressprout/internal/themes"
)

func TestThemeUpgradeActivatesOnlyANewerVersionOfTheActiveTheme(t *testing.T) {
	digest := func(c byte) string { return strings.Repeat(string(c), 64) }
	release := themes.Reference{ID: "pressprout.product", Version: "3.3.0", Digest: digest('b')}
	for _, tc := range []struct {
		name     string
		active   *storage.ThemeReference
		activate bool
		reason   string
	}{
		{"older version of the same theme", &storage.ThemeReference{ID: "pressprout.product", Version: "3.1.0", Digest: digest('a')}, true, ""},
		{"older patch release", &storage.ThemeReference{ID: "pressprout.product", Version: "3.2.9", Digest: digest('a')}, true, ""},
		{"built-in theme", nil, false, "no theme release is active"},
		{"another theme", &storage.ThemeReference{ID: "studio.north", Version: "1.0.0", Digest: digest('a')}, false, "another theme"},
		{"the site's own Customize release", &storage.ThemeReference{ID: themes.CustomThemeID([16]byte{1}), Version: "1.0.0", Digest: digest('a')}, false, "another theme"},
		{"newer version", &storage.ThemeReference{ID: "pressprout.product", Version: "3.10.0", Digest: digest('a')}, false, "newer version"},
		{"the same release", &storage.ThemeReference{ID: "pressprout.product", Version: "3.3.0", Digest: digest('b')}, false, "already active"},
		{"same version, other package", &storage.ThemeReference{ID: "pressprout.product", Version: "3.3.0", Digest: digest('c')}, false, "new version"},
	} {
		activate, reason := themeUpgradeDecision(tc.active, release)
		if activate != tc.activate || !strings.Contains(reason, tc.reason) {
			t.Errorf("%s: activate %v (%q), want %v containing %q", tc.name, activate, reason, tc.activate, tc.reason)
		}
	}
}
