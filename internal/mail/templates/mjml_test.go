package templates

import (
	"slices"
	"strings"
	"testing"
)

func design(blocks string) string {
	return MJMLPrefix + `<mjml><mj-body background-color="#f2f4f3"><mj-section background-color="#ffffff"><mj-column>` +
		blocks + `</mj-column></mj-section></mj-body></mjml>`
}

func TestDesignAlternatives(t *testing.T) {
	n, _ := Lookup(PasswordReset)
	draft := Text{Subject: "Reset", Body: design(`<mj-text color="#223322" font-size="26px" font-weight="bold">Hello &amp; welcome</mj-text>
		<mj-divider border-color="#dddddd"/><mj-spacer height="20px"/>
		<mj-image src="https://example.org/banner.png" alt="Company"/>
		<mj-text>Open in {{expires_minutes}} minutes.
Next line</mj-text>
		<mj-button background-color="#276b43" color="#ffffff" align="center" href="{{reset_link}}">Reset now</mj-button>`)}
	if problems := n.Validate(draft); len(problems) != 0 {
		t.Fatal(problems)
	}
	const link = "https://desk.example/admin/?a=1&b=2#reset-password=sample"
	_, body := n.Render(draft, map[string]string{"reset_link": link, "expires_minutes": "30"})
	parts, err := MessageParts(body, "ar")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`dir="rtl"`, `lang="ar"`, `<table`, `font-size:26px`, `#276b43`, `Hello &amp; welcome`, `href="https://desk.example/admin/?a=1&amp;b=2#reset-password=sample"`, `https://example.org/banner.png`, `<br`} {
		if !strings.Contains(parts.HTML, want) {
			t.Errorf("HTML missing %q", want)
		}
	}
	for _, want := range []string{"Hello & welcome", "Open in 30 minutes.", "Next line", "Reset now", link} {
		if !strings.Contains(parts.Text, want) {
			t.Errorf("text %q missing %q", parts.Text, want)
		}
	}
	if strings.Contains(parts.HTML, "fonts.googleapis.com") || strings.Contains(parts.Text, "<mj-") {
		t.Fatal("unexpected font request or source markup")
	}
}

func TestDesignSubstitutesOnlyTextAndLinkTargets(t *testing.T) {
	n, _ := Lookup(FormSubmission)
	value := `</mj-text><mj-raw><script>bad()</script></mj-raw> {{receipt_id}} & "quotes"`
	_, body := n.Render(Text{Subject: "News", Body: design(`<mj-text>{{form_title}}</mj-text>`)}, map[string]string{"form_title": value})
	parts, err := MessageParts(body, "en")
	if err != nil || strings.Contains(parts.HTML, "<script>") || !strings.Contains(parts.HTML, "&lt;script&gt;") || parts.Text != value {
		t.Fatalf("unsafe substitution or lost text: %v %q", err, parts.Text)
	}
	// A substituted value cannot switch a plain message to the visual format.
	_, body = n.Render(Text{Subject: "News", Body: "{{form_title}}"}, map[string]string{"form_title": design("<mj-text>Literal</mj-text>")})
	parts, err = MessageParts(body, "en")
	if err != nil || parts.Text != body || strings.Contains(parts.HTML, "<table") {
		t.Fatalf("plain text changed: %v", err)
	}
	reset, _ := Lookup(PasswordReset)
	draft := Text{Subject: "Reset", Body: design("<mj-text>Open {{reset_link}}</mj-text>")}
	_, body = reset.Render(draft, reset.Samples())
	parts, err = MessageParts(body, "en")
	if err != nil || !strings.Contains(parts.HTML, `href="`+reset.Samples()["reset_link"]+`"`) {
		t.Fatalf("reset link not clickable: %v", err)
	}
}

func TestMultiColumnDesign(t *testing.T) {
	n, _ := Lookup(PasswordReset)
	sections := `<mj-section padding="8px"><mj-column><mj-text>Welcome</mj-text></mj-column></mj-section>
	<mj-section><mj-column width="35%" background-color="#ffffff" padding="4px">
	<mj-image width="100px" align="left" src="https://example.org/logo.png" alt="Logo"/>
	<mj-text padding="0px">Left side</mj-text></mj-column>
	<mj-column width="65%"><mj-divider border-width="1px"/>
	<mj-button font-size="15px" border-radius="6px" href="{{reset_link}}">Reset now</mj-button></mj-column></mj-section>
	<mj-section><mj-column><mj-text>Footer</mj-text></mj-column><mj-column/><mj-column/></mj-section>`
	draft := Text{Subject: "Reset", Body: MJMLPrefix + "<mjml><mj-body>" + sections + "</mj-body></mjml>"}
	if problems := n.Validate(draft); len(problems) > 0 {
		t.Fatal(problems)
	}
	_, body := n.Render(draft, n.Samples())
	parts, err := MessageParts(body, "en")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"mj-column-per-35", "mj-column-per-65", "mj-column-per-33", "@media", "width:35%", "border-radius:6px"} {
		if !strings.Contains(parts.HTML, want) {
			t.Errorf("missing %q in responsive HTML", want)
		}
	}
	text := parts.Text
	for _, want := range []string{"Welcome", "Left side", "Reset now", n.Samples()["reset_link"], "Footer"} {
		var ok bool
		_, text, ok = strings.Cut(text, want)
		if !ok {
			t.Fatalf("missing or misplaced %q in %q", want, parts.Text)
		}
	}
}

func TestMailLayoutBoundaries(t *testing.T) {
	n, _ := Lookup(PasswordChanged)
	const valid = `<mj-section><mj-column><mj-text>Hello</mj-text></mj-column></mj-section>`
	for _, extra := range []string{
		`<mj-section/>`, `<mj-column/>`, `</mj-body><mj-body>`, `</mj-body></mjml><mjml><mj-body>`,
		`<mj-section><mj-column width="40%"/><mj-column/></mj-section>`,
		`<mj-section><mj-column width="40%"/><mj-column width="65%"/></mj-section>`,
		`<mj-section><mj-column width="100px"/></mj-section>`,
		`<mj-section padding="100px"><mj-column/></mj-section>`,
		`<mj-section>` + strings.Repeat("<mj-column/>", 5) + `</mj-section>`,
		strings.Repeat("<mj-section><mj-column/></mj-section>", 40),
	} {
		if _, err := emailMarkup("<mjml><mj-body>"+valid+extra+"</mj-body></mjml>", "en", &n); err == nil {
			t.Errorf("accepted %s", extra)
		}
	}
	for _, source := range []string{valid, `<mj-divider/>`, `<mj-button href="{{invite_link}}">Invite</mj-button>`} {
		if !ValidPattern(source) {
			t.Errorf("refused pattern %q", source)
		}
	}
	for _, source := range []string{"", valid + valid, "<mj-body/>", "<mj-text/>", "<mj-text>{{unknown}}</mj-text>",
		"<mj-image/>", `<mj-button href="javascript:alert(1)">Go</mj-button>`, `<mj-text>Hi</mj-text><mj-divider/>`} {
		if ValidPattern(source) {
			t.Errorf("accepted pattern %q", source)
		}
	}
}

func TestDesignWithoutOptionalDeskOrigin(t *testing.T) {
	n, _ := Lookup(ReviewRequested)
	draft := Text{Subject: "Review", Body: design(`<mj-text>Review requested</mj-text><mj-button href="{{review_link}}">Open the desk</mj-button>`)}
	if problems := n.Validate(draft); len(problems) != 0 {
		t.Fatal(problems)
	}
	_, body := n.Render(draft, nil)
	parts, err := MessageParts(body, "en")
	if err != nil || !strings.Contains(parts.Text, "Open the desk") || strings.Contains(parts.HTML, "href=") {
		t.Fatalf("missing optional link: %q %v", parts.Text, err)
	}
}

func TestDesignRefusesUnsafeOrIncompleteMarkup(t *testing.T) {
	n, _ := Lookup(PasswordReset)
	for _, blocks := range []string{
		`<mj-text><img src="x"/></mj-text>`, `<mj-text onclick="bad()">Click</mj-text>`,
		`<mj-raw>{{reset_link}}</mj-raw>`, `<mj-include path="file"/>`, `<!--{{reset_link}}-->`,
		`<mj-text color="url(x)">Body</mj-text>`, `<mj-button href="javascript:alert(1)">Go</mj-button>`,
		`<mj-button href="https://example.org/?token={{reset_link}}">Go</mj-button>`,
		`<mj-button href="{{expires_minutes}}">Go</mj-button>`,
		`<mj-button href="https://example.org">{{reset_link}}</mj-button>`,
		`<mj-image src="https://example.org/{{reset_link}}"/>`, `<mj-image src="data:image/png;base64,xx"/>`,
		`<mj-text>https://example.org/?token={{reset_link}}</mj-text>`,
		`<mj-text align="right" align="left">Hello</mj-text>`, `<mj-text style="color:red">Hi</mj-text>`,
		`<mj-text><![CDATA[{{reset_link}}]]></mj-text>`,
		`<mj-text>Missing end`, `<mj-divider/>`, strings.Repeat("<mj-text>Hi</mj-text>", 41),
	} {
		problems := n.Validate(Text{Subject: "Reset", Body: design(blocks)})
		if !slices.Contains(problems, Problem{Field: "body", Code: "invalid-mjml"}) {
			t.Errorf("accepted %q: %v", blocks, problems)
		}
	}
	for _, tc := range []struct{ content, code string }{
		{"Hello", "missing-variable"}, {"{{wrong}}", "unknown-variable"}, {"{{oops", "malformed-placeholder"},
	} {
		problems := n.Validate(Text{Subject: "Reset", Body: design("<mj-text>" + tc.content + "</mj-text>")})
		if !slices.ContainsFunc(problems, func(p Problem) bool { return p.Code == tc.code }) {
			t.Errorf("missing %s: %v", tc.code, problems)
		}
	}
}
