package svgsanitize

import "strings"

// CSS is checked rather than parsed: a style sheet or declaration survives only
// if it cannot name anything outside the document. Escapes are refused because
// they can spell any identifier, so every function name is read literally.

// cssFunctions may appear in a style sheet, a style attribute or a presentation
// attribute. url() is further limited to local fragments. image-set(), src(),
// cross-fade(), element(), env() and anything unknown are refused.
var cssFunctions = set(
	"url", "rgb", "rgba", "hsl", "hsla", "hwb", "lab", "lch", "oklab", "oklch", "color", "color-mix",
	"calc", "min", "max", "clamp", "var",
	"matrix", "matrix3d", "translate", "translatex", "translatey", "translatez", "translate3d",
	"scale", "scalex", "scaley", "scalez", "scale3d", "rotate", "rotatex", "rotatey", "rotatez", "rotate3d",
	"skew", "skewx", "skewy", "perspective",
	"cubic-bezier", "steps", "linear",
	"blur", "brightness", "contrast", "drop-shadow", "grayscale", "hue-rotate", "invert", "opacity",
	"saturate", "sepia",
)

// cssAtRules may start a rule in a style sheet. @import, @font-face and
// @namespace would name other resources; nothing else is needed for drawing.
var cssAtRules = []string{"media", "keyframes", "-webkit-keyframes"}

// cleanCSS returns the style sheet (sheet) or declaration list without comments,
// or false when it must be dropped.
func cleanCSS(css string, sheet bool) (string, bool) {
	css, ok := stripCSSComments(css)
	if !ok || strings.ContainsAny(css, "\\<\x00") {
		return "", false
	}
	lower := strings.ToLower(css)
	for i := strings.IndexByte(lower, '@'); i >= 0; i = nextIndex(lower, '@', i) {
		if !sheet || !atRuleAllowed(lower[i+1:]) {
			return "", false
		}
	}
	if !cssFunctionsAllowed(lower) {
		return "", false
	}
	return strings.TrimSpace(css), true
}

// safeCSSValue checks a presentation attribute, which browsers parse as a CSS
// value. It must not reach outside the document either.
func safeCSSValue(value string) bool {
	if strings.ContainsAny(value, "\\<@;{}\x00") || strings.Contains(value, "/*") {
		return false
	}
	return cssFunctionsAllowed(strings.ToLower(value))
}

func nextIndex(s string, b byte, after int) int {
	i := strings.IndexByte(s[after+1:], b)
	if i < 0 {
		return -1
	}
	return after + 1 + i
}

func atRuleAllowed(rest string) bool {
	for _, name := range cssAtRules {
		if after, ok := strings.CutPrefix(rest, name); ok && (after == "" || !isNameByte(after[0])) {
			return true
		}
	}
	return false
}

// cssFunctionsAllowed finds every function name and checks it. Every url()
// argument must be a local fragment.
func cssFunctionsAllowed(lower string) bool {
	for i := 0; i < len(lower); i++ {
		if lower[i] != '(' {
			continue
		}
		// CSS joins a name and "(" only without whitespace: "and (" in a
		// media query is a group, and so is "url (" in any browser.
		end := i
		start := end
		for start > 0 && isNameByte(lower[start-1]) {
			start--
		}
		if start == end {
			// A parenthesized group such as a media query feature.
			continue
		}
		name := lower[start:end]
		if !cssFunctions[name] {
			return false
		}
		if name == "url" && !localURLArgument(lower[i+1:]) {
			return false
		}
	}
	return true
}

// localURLArgument accepts url(#id), url('#id') and url("#id").
func localURLArgument(rest string) bool {
	rest = strings.TrimLeft(rest, " \t\r\n\f")
	quote := byte(0)
	if rest != "" && (rest[0] == '"' || rest[0] == '\'') {
		quote, rest = rest[0], rest[1:]
	}
	end := strings.IndexByte(rest, ')')
	if end < 0 {
		return false
	}
	arg := strings.TrimRight(rest[:end], " \t\r\n\f")
	if quote != 0 {
		closing := strings.IndexByte(arg, quote)
		if closing != len(arg)-1 {
			return false
		}
		arg = arg[:closing]
	}
	return localFragment(arg)
}

func stripCSSComments(css string) (string, bool) {
	var out strings.Builder
	for {
		start := strings.Index(css, "/*")
		if start < 0 {
			out.WriteString(css)
			return out.String(), true
		}
		end := strings.Index(css[start+2:], "*/")
		if end < 0 {
			return "", false
		}
		out.WriteString(css[:start])
		// A comment separates tokens; keep the separation.
		out.WriteByte(' ')
		css = css[start+2+end+2:]
	}
}

func isNameByte(b byte) bool {
	return b == '-' || b == '_' || b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z' || b >= '0' && b <= '9' || b >= 0x80
}
