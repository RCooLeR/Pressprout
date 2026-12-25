import assert from "node:assert/strict";
import test from "node:test";
import {fileURLToPath} from "node:url";
import {build} from "esbuild";

// The SEO settings form model: round trips between the saved settings and the editable draft, the
// checks that mirror content.SiteSEO.Validate on the server, and that every problem it reports
// has a message in the SEO catalog.
const load = async path => {
  const {outputFiles} = await build({entryPoints: [fileURLToPath(new URL(path, import.meta.url))], bundle: true, platform: "node", format: "esm", write: false});
  return import(`data:text/javascript;base64,${Buffer.from(outputFiles[0].text).toString("base64")}`);
};
const seo = await load("../src/features/seo/seo-api.ts");
const {seoMessages} = await load("../src/features/seo/seo-messages.ts");
const logo = "7d2f8a2e-3b1c-4d5e-8f90-1a2b3c4d5e6f";

test("round-trips saved settings through the draft and drops blank members", () => {
  const settings = {
    title_pattern: "{title} | Library", description: "Site default", social_title: "Share", social_description: "Shared text",
    organization_name: "Library", organization_url: "https://library.example/", x_username: "library_news",
    social_image: logo, organization_logo: logo, organization_same_as: ["https://social.example/a", "https://video.example/b"],
    types: {guide: {title_pattern: "{title} guide"}, note: {description: "Notes"}},
  };
  const draft = seo.toDraft({version: 3, settings});
  assert.equal(draft.same_as, "https://social.example/a\nhttps://video.example/b");
  assert.deepEqual(seo.toSettings(draft), settings);
  draft.types.event = {title_pattern: "  ", description: ""};
  draft.x_username = "@library_news";
  draft.same_as += "\n\n";
  draft.description = "  Site default ";
  assert.deepEqual(seo.toSettings(draft), settings);
  assert.deepEqual(seo.toSettings(seo.toDraft({version: 0, settings: {}})), {});
});

test("fingerprints ignore key order and blank entries", () => {
  const a = seo.toDraft({version: 1, settings: {title_pattern: "{title}", types: {a: {description: "A"}, b: {title_pattern: "{title} b"}}}});
  const b = seo.toDraft({version: 1, settings: {types: {b: {title_pattern: "{title} b"}, a: {description: "A"}}, title_pattern: "{title}"}});
  b.types.c = {title_pattern: "", description: ""};
  assert.equal(seo.fingerprint(a), seo.fingerprint(b));
  b.types.c.description = "C";
  assert.notEqual(seo.fingerprint(a), seo.fingerprint(b));
});

test("checks values as the server does", () => {
  const blank = seo.toDraft({version: 0, settings: {}});
  assert.equal(seo.hasIssues(seo.draftIssues(blank)), false);
  const check = (change, member) => {
    const draft = {...structuredClone(blank), ...change};
    const issues = seo.draftIssues(draft);
    assert.ok(member in issues || member in issues.types, `expected a problem with ${member} for ${JSON.stringify(change)}`);
    assert.equal(seo.hasIssues(issues), true);
  };
  check({title_pattern: "Library"}, "title_pattern");
  check({title_pattern: "{title} {title}"}, "title_pattern");
  check({title_pattern: "{title} {page}"}, "title_pattern");
  check({title_separator: " | "}, "title_separator");
  check({verification: {...blank.verification, google: "<script>"}}, "verification");
  check({robots_txt: "a".repeat(8193)}, "robots_txt");
  check({description: "line\nbreak"}, "description");
  check({social_title: "あ".repeat(257)}, "social_title");
  check({description: "漢".repeat(513)}, "description");
  assert.equal(seo.hasIssues(seo.draftIssues({...structuredClone(blank), social_title: "あ".repeat(256), description: "漢".repeat(512),
    types: {guide: {title_pattern: `{title}${"あ".repeat(249)}`, description: "漢".repeat(512)}}})), false);
  check({organization_name: "Library"}, "organization_url");
  check({organization_url: "https://library.example/"}, "organization");
  check({organization_name: "Library", organization_url: "http://library.example/"}, "organization_url");
  check({organization_name: "Library", organization_url: "https://library.example/?a=b"}, "organization_url");
  check({x_username: "a name"}, "x_username");
  check({x_username: "sixteen_letters_"}, "x_username");
  check({same_as: "https://social.example/a"}, "same_as");
  check({organization_logo: logo}, "organization_logo");
  check({organization_name: "Library", organization_url: "https://library.example/", same_as: "https://a.example/\nhttps://a.example/"}, "same_as");
  check({organization_name: "Library", organization_url: "https://library.example/", same_as: Array.from({length: 11}, (_, i) => `https://a.example/${i}`).join("\n")}, "same_as");
  check({types: {guide: {title_pattern: "Guide", description: ""}}}, "guide");
  const valid = {...structuredClone(blank), organization_name: "Library", organization_url: "https://library.example/",
    same_as: "https://social.example/a", organization_logo: logo, x_username: "@library_news", title_pattern: "{title} — Library"};
  assert.equal(seo.hasIssues(seo.draftIssues(valid)), false);
  assert.equal(seo.applyPattern("{title} — Library", "Water"), "Water — Library");
  assert.equal(seo.applyPattern("", "Water"), "Water");
  assert.equal(seo.applyPattern("{title} {sep} {site}", "$&", "$& {sep}", "|"), "$& | $& {sep}");
});

test("every reported problem has a catalog message", () => {
  const draft = {...seo.toDraft({version: 0, settings: {}}), title_pattern: "x\n", description: "漢".repeat(513), organization_name: "x\n",
    organization_url: "ftp://x", x_username: "!", same_as: "nope", organization_logo: logo, types: {a: {title_pattern: "{", description: "\u0007"}}};
  const issues = seo.draftIssues(draft);
  const keys = [...Object.entries(issues).filter(([key]) => key !== "types").map(([, value]) => value),
    ...Object.values(issues.types).flatMap(entry => Object.values(entry)),
    "Use {title} exactly once; {site} and {sep} are the other placeholders.", "Use at most {limit} bytes.", "Use at most {limit} characters.", "List at most 10 profiles.",
    "Use up to 8 characters without spaces at either end or braces.", "Paste the verification code or its meta tag.",
    "Remove control characters other than line breaks and tabs.",
    "Enter the organization's name with its address.", "List distinct https:// addresses, one per line.",
    "Turn on the public rendition of this image in the media library, or choose another."];
  for (const key of keys) assert.ok(Object.hasOwn(seoMessages, key), `missing message ${key}`);
});

test("titles use {site} and {sep} like the server", () => {
  assert.equal(seo.applyPattern("{title} {sep} {site}", "Water", "Library"), "Water – Library");
  assert.equal(seo.applyPattern("{title} {sep} {site}", "Water", "Library", "|"), "Water | Library");
  assert.equal(seo.applyPattern("{title} {sep} {site}", "Water"), "Water");
  assert.equal(seo.applyPattern("{site} {sep} Guides {sep} {title}", "Maps"), "Guides – Maps");
  assert.equal(seo.patternIssue("{site} {sep} {title}"), undefined);
  assert.ok(seo.patternIssue("{site} {sep}"));
  assert.equal(seo.separatorIssue("·"), undefined);
  assert.ok(seo.separatorIssue("123456789"));
});

test("round-trips robots, schema, verification and robots.txt", () => {
  const settings = {
    title_pattern: "{title} {sep} {site}", title_separator: "|",
    verification: {google: "abc_DEF-1", bing: "0123ABCD"},
    robots_txt: "User-agent: *\nDisallow: /drafts/",
    types: {landing: {robots: {noindex: true, noarchive: true}, schema_type: "WebPage"}, news: {schema_type: "NewsArticle"}},
  };
  const draft = seo.toDraft({version: 2, settings});
  assert.equal(draft.types.landing.robots.noindex, true);
  assert.equal(draft.types.landing.robots.nofollow, false);
  assert.deepEqual(seo.toSettings(draft), settings);
  draft.verification.yandex = '<meta name="yandex-verification" content="ya-123" />';
  draft.robots_txt = "User-agent: *\r\nDisallow: /drafts/\r\n\r\n";
  draft.types.news.robots.nosnippet = true;
  const saved = seo.toSettings(draft);
  assert.equal(saved.verification.yandex, "ya-123");
  assert.equal(saved.robots_txt, "User-agent: *\nDisallow: /drafts/");
  assert.deepEqual(saved.types.news, {robots: {nosnippet: true}, schema_type: "NewsArticle"});
  draft.types.landing = seo.emptyTypeDraft();
  assert.equal("landing" in seo.toSettings(draft).types, false);
  assert.equal(seo.hasIssues(seo.draftIssues(draft)), false);
});
