import assert from "node:assert/strict";
import test from "node:test";
import {fileURLToPath} from "node:url";
import {build} from "esbuild";
import {chromium} from "playwright";

test("ACF rich HTML codec", async t => {
  const {outputFiles} = await build({
    stdin: {
      contents: 'import {parseRichHTML as parse, formatRichHTML as format} from "./rich-html"; window.richHTML = {parse, format};',
      resolveDir: fileURLToPath(new URL("../src", import.meta.url)),
    },
    bundle: true,
    write: false,
  });
  const browser = await chromium.launch({
    channel: process.env.PRESSPROUT_BROWSER_CHANNEL ?? "chrome",
    args: ["--no-proxy-server"],
  });
  t.after(() => browser.close());
  const page = await browser.newPage();
  const requests = [];
  await page.route("**/*", route => {
    requests.push(route.request().url());
    return route.abort();
  });
  await page.addScriptTag({content: outputFiles[0].text});
  const read = source => page.evaluate(value => window.richHTML.parse(value), source);
  const canonical = source => page.evaluate(value => {
    const {parse, format} = window.richHTML;
    const doc = parse(value);
    if (!doc) throw new Error("Expected editable HTML");
    return format(doc);
  }, source);

  await t.test("simple WordPress source and explicit paragraphs", async () => {
    assert.equal(await canonical(""), "");
    assert.equal(await canonical("One\r\nTwo\r\n \r\n<i>Three</i>"), "<p>One<br>Two</p><p><em>Three</em></p>");
    assert.equal(await canonical("Hello <b>world</b><br />Again"), "<p>Hello <strong>world</strong><br>Again</p>");
    assert.equal(await canonical(" <P>One</P>\n  <p><br></p> "), "<p>One</p><p><br></p>");
    assert.equal(await canonical("<p></p><p>One</p>"), "<p></p><p>One</p>");
  });

  await t.test("ASCII margin trim preserves long interior whitespace and nonbreaking spaces", async () => {
    const text = "\u00a0Indented" + " ".repeat(90_000) + "text\u00a0";
    const source = "\t".repeat(45_000) + text + "\t".repeat(45_000) + "\r\n";
    assert.deepEqual(await read(source), {type: "doc", content: [
      {type: "paragraph", content: [{type: "text", text}]},
    ]});
  });

  await t.test("WordPress line breaks inside paragraphs, formatting, and after a break tag", async () => {
    assert.equal(await canonical("<p>One\r\nTwo</p>"), "<p>One<br>Two</p>");
    assert.equal(await canonical("<strong><i>One\nTwo</i></strong>"), "<p><strong><em>One</em></strong><br><strong><em>Two</em></strong></p>");
    assert.equal(await canonical("One<br>\nTwo"), "<p>One<br>Two</p>");
    assert.equal(await canonical("<p>One<br />\r\nTwo</p>\n<p>Three</p>"), "<p>One<br>Two</p><p>Three</p>");
  });

  await t.test("structured HTML preserves headings, quotes, and nested list labels", async () => {
    const source = '<H6>Heading &amp; title</H6>\n<blockquote><p>One</p><p><em>Two</em></p></blockquote>' +
      '<ol start=-2><li>\n  Label <b>bold</b>\n  <ul><li>Child</li></ul>\n</li><li><p>First</p><p>Second</p></li></ol>';
    const expected = '<h6>Heading &amp; title</h6><blockquote><p>One</p><p><em>Two</em></p></blockquote>' +
      '<ol start="-2"><li>Label <strong>bold</strong><ul><li>Child</li></ul></li><li><p>First</p><p>Second</p></li></ol>';
    assert.equal(await canonical(source), expected);
    assert.deepEqual(await read(expected), await read(source));
    assert.deepEqual((await read(source)).content.map(({type, attrs}) => ({type, attrs})), [
      {type: "heading", attrs: {level: 6}},
      {type: "blockquote", attrs: undefined},
      {type: "orderedList", attrs: {start: -2}},
    ]);
    assert.equal(await canonical('<blockquote>Simple quote</blockquote><ol start="0"><li><p>Item</p></li></ol>'),
      '<blockquote><p>Simple quote</p></blockquote><ol start="0"><li><p>Item</p></li></ol>');
    for (let level = 1; level <= 6; level++) {
      const heading = '<h' + level + '>Heading</h' + level + '>';
      assert.equal(await canonical(heading), heading);
    }
  });

  await t.test("WordPress implicit paragraphs can surround block markup and repeat inside quotes", async () => {
    const source = 'Intro\n\n<h2>Title</h2>\n\nProse\n\nNext\n<ul><li>Item</li></ul>\nTail';
    const expected = '<p>Intro</p><h2>Title</h2><p>Prose</p><p>Next</p><ul><li>Item</li></ul><p>Tail</p>';
    assert.equal(await canonical(source), expected);
    assert.deepEqual(await read(source), await read(expected));
    assert.equal(await canonical('<p>One</p>two'), '<p>One</p><p>two</p>');
    assert.equal(await canonical('<blockquote>First <em>quotation</em>.\r\n\r\nSecond paragraph.</blockquote>'),
      '<blockquote><p>First <em>quotation</em>.</p><p>Second paragraph.</p></blockquote>');
    assert.equal(await canonical('<blockquote>Mixed<p>Second</p>\n\n  <em>Third</em> <b>word</b>\n</blockquote>'),
      '<blockquote><p>Mixed</p><p>Second</p><p><em>Third</em> <strong>word</strong></p></blockquote>');
    assert.equal(await canonical('  <em>One</em> \t <b>Two</b>\n<h2>Title</h2>\n  Tail  '),
      '<p><em>One</em> \t <strong>Two</strong></p><h2>Title</h2><p>Tail</p>');
    assert.equal(await canonical('First  <em>word</em>  continues. <p>Next</p>'),
      '<p>First  <em>word</em>  continues. </p><p>Next</p>');
  });

  await t.test("WordPress bare list labels can be followed by other paragraphs", async () => {
    assert.equal(await canonical('<ol><li>First\n\nSecond</li></ol>'),
      '<ol><li>First<p>Second</p></li></ol>');
    assert.equal(await canonical('<ul><li>Text<ul><li>Child</li></ul>Tail</li></ul>'),
      '<ul><li>Text<ul><li>Child</li></ul><p>Tail</p></li></ul>');
    assert.equal(await canonical('<ul><li>Label<br>\n<ul><li>Child</li></ul></li></ul>'),
      '<ul><li>Label<ul><li>Child</li></ul></li></ul>');
  });

  await t.test("editing a sibling preserves explicit and bare nested list labels", async () => {
    const list = '<ul><li><p>Explicit</p><ol><li>Child<p>Second paragraph</p></li></ol></li>' +
      '<li>Bare<ul><li><p>Nested explicit</p></li></ul></li><li><p>Single explicit</p></li></ul>';
    const source = '<h2>Heading</h2>' + list;
    const result = await page.evaluate(value => {
      const {parse, format} = window.richHTML;
      const doc = parse(value);
      doc.content[0].content[0].text = "Edited";
      return format(doc);
    }, source);
    assert.equal(result, '<h2>Edited</h2>' + list);
    assert.deepEqual((await read(result)).content[1], (await read(source)).content[1]);
  });

  await t.test("structured HTML preserves supported starts and rejects ambiguous list markup", async () => {
    for (const start of [-2147483648, 0, 2, 2147483647]) {
      const source = '<ol start="' + start + '"><li>A</li></ol>';
      assert.equal((await read(source)).content[0].attrs.start, start);
      assert.equal(await canonical(source), source);
    }
    assert.equal(await canonical('<ol start="1"><li></li></ol>'), '<ol><li></li></ol>');
    for (const source of [
      '<ol start="2147483648"><li>x</li></ol>', '<ol start="-2147483649"><li>x</li></ol>',
      '<ol start="1.2"><li>x</li></ol>', '<ol reversed><li>x</li></ol>', '<ol type="a"><li>x</li></ol>',
      '<ul start="3"><li>x</li></ul>', '<ol><li value="3">x</li></ol>', '<ul><p>x</p></ul>', '<ul></ul>',
      '<ul><li>x<li>y</li></ul>', '<li>x</li>', '<h2><p>x</p></h2>', '<h1 class="title">Heading</h1>',
      '<blockquote cite="/x"><p>Quote</p></blockquote>', '<blockquote><em>One\n\nTwo</em></blockquote>',
      '<ul><li><h2>Heading without a label</h2></li></ul>',
    ]) assert.equal(await read(source), undefined, source);
  });

  await t.test("references, Unicode, and differently nested combined marks", async () => {
    const source = '<em><b>café &amp; &NotEqualTilde;</b></em><strong><i>🙂</i></strong>' +
      '<a HREF="https://example.test/?q=&quot;&notin=2&amp;x=3"><code><del>link</del></code></a>';
    const expected = '<p><strong><em>café &amp; ≂̸🙂</em></strong>' +
      '<a href="https://example.test/?q=&quot;&amp;notin=2&amp;x=3"><s><code>link</code></s></a></p>';
    assert.equal(await canonical(source), expected);
    assert.equal(await canonical(expected), expected);
    assert.equal(await canonical("<strong>one<br>two</strong>"), "<p><strong>one</strong><br><strong>two</strong></p>");
    assert.equal(await canonical("&lt;img src=x&gt; &amp; &#91;gallery&#93;"), "<p>&lt;img src=x&gt; &amp; &#91;gallery&#93;</p>");
  });

  await t.test("editing mixed formatting keeps a continuous anchor", async () => {
    const source = '<p><a href="/x">a<strong>b</strong>c</a><br><a href="/x">d</a> <a href="/y">e</a></p>';
    const result = await page.evaluate(value => {
      const {parse, format} = window.richHTML;
      const doc = parse(value);
      const original = format(doc);
      const boldRun = doc.content[0].content[1];
      boldRun.text += "!";
      boldRun.marks.reverse();
      const edited = format(doc);
      const anchors = [...new DOMParser().parseFromString(edited, "text/html").querySelectorAll("a")]
        .map(anchor => [anchor.getAttribute("href"), anchor.textContent]);
      const reopened = parse(edited);
      reopened.content[0].content[1].text = "b";
      return {anchors, edited, original, reverted: format(reopened)};
    }, source);
    assert.deepEqual(result.anchors, [["/x", "ab!c"], ["/x", "d"], ["/y", "e"]]);
    assert.equal(result.edited, source.replace(">b<", ">b!<"));
    assert.equal(result.original, source);
    assert.equal(result.reverted, source);
  });

  await t.test("independent keyboard focus targets keep source mode where necessary", async () => {
    for (const source of [
      '<a href="/x"></a>empty',
      '<a href="/x"><strong></strong> </a>',
      '<a href="/x">One</a><a href="/x">Two</a>',
      '<strong><a href="/x">One</a></strong><em><a href="&#47;x">Two</a></em>',
    ]) assert.equal(await read(source), undefined, source);

    assert.equal(await canonical('<a href="/x">One</a> <a href="/x">Two</a>'),
      '<p><a href="/x">One</a> <a href="/x">Two</a></p>');
    assert.equal(await canonical('<a href="/x">One</a><a href="/y">Two</a>'),
      '<p><a href="/x">One</a><a href="/y">Two</a></p>');
  });

  await t.test("supported link options survive the visual codec and keep distinct anchors", async () => {
    const source = '<a rel="ME&#9;friend attachment Plug.In_2-tag me NOFOLLOW" TARGET="_BLANK" href="/x">One</a><a href="/x" target="_self">Two</a>';
    assert.equal(await canonical(source),
      '<p><a href="/x" target="_blank" rel="me friend attachment plug.in_2-tag nofollow">One</a><a href="/x" target="_self">Two</a></p>');
    assert.equal(await canonical('<p><a href="/x" target="_blank">Open</a></p>'), '<p><a href="/x" target="_blank">Open</a></p>');
  });

  await t.test("superscript and subscript preserve markup in headings, paragraphs and list labels", async () => {
    const source = '<h2>H<SUB>2</SUB>O</h2><p><sup><em><a href="/science" target="_blank" rel="ugc">2</a></em></sup></p>' +
      '<ul><li>CO<sub>2</sub></li></ul>';
    const expected = '<h2>H<sub>2</sub>O</h2><p><a href="/science" target="_blank" rel="ugc"><em><sup>2</sup></em></a></p>' +
      '<ul><li>CO<sub>2</sub></li></ul>';
    assert.equal(await canonical(source), expected);
    assert.equal(await canonical(expected), expected);
    for (const nested of ["<sup><sub>2</sub></sup>","<sub><sup>2</sup></sub>",
      "<sup><strong><sup>2</sup></strong></sup>","<sub><sub>2</sub></sub>","<sup style='vertical-align:baseline'>2</sup>"]) {
      assert.equal(await read(nested), undefined);
    }
  });

  await t.test("literal shortcode-looking user content can reopen after edit", async () => {
    const doc = {type: "doc", content: [{type: "paragraph", content: [{type: "text", text: '[gallery] <tag>&"'}]}]};
    const html = await page.evaluate(value => window.richHTML.format(value), doc);
    assert.equal(html, "<p>&#91;gallery&#93; &lt;tag&gt;&amp;&quot;</p>");
    assert.deepEqual(await read(html), doc);
  });

  await t.test("heading anchor IDs on h2 through h6 round-trip while invalid ones stay source-only", async () => {
    for (let level = 2; level <= 6; level++) {
      const heading = `<h${level} id="section-${level}">Heading ${level}</h${level}>`;
      assert.equal(await canonical(heading), heading);
    }
    assert.equal(await canonical('<H3 ID="details">Details</H3><p>Text</p>'), '<h3 id="details">Details</h3><p>Text</p>');
    for (const bad of [
      '<h1 id="top">Top</h1>',
      '<p id="details">Text</p>',
      '<h3 id="Two Words">Details</h3>',
      '<h3 id="Details">Details</h3>',
      '<h3 id="10000000-0000-4000-8000-000000000001">Details</h3>',
      '<h3 id="details" class="lead">Details</h3>',
      '<h3 id="a" id="b">Details</h3>',
    ]) assert.equal(await read(bad), undefined, bad);
  });

  await t.test("unsupported source falls back without loading resources", async () => {
    for (const source of [
      "<!--more-->", "[gallery ids='1']", "[gallery <b>x</b>]", "<p>one\n\ntwo</p>", "<p>one<p>two</p>",
      "<b><em>crossed</b></em>", "<strong><b>duplicate</b></strong>", "first<br>\n\nsecond", "<em>one\n \ntwo</em>",
      "<a href='/safe'>One\nTwo</a>", "<a href='/safe'>One<br>Two</a>",
      "<a href='/safe' rel='me OpEnEr'>link</a>", "<a href='/safe' rel='attachment _plugin'>link</a>",
      "<a href='/safe' rel='me&#160;friend'>link</a>", "<a href='/safe' rel='a/b'>link</a>",
      "<a href='/safe' href='/other'>link</a>", "<a href='/safe' target='named'>link</a>",
      "<a href=/safe>link</a>", "<a href='&#106;avascript:alert(1)'>link</a>",
      "<a href='//example.test'>link</a>", "<br class='break'>",
      '<img src="https://example.test/pixel">', '<iframe src="https://example.test/"></iframe>',
    ]) assert.equal(await read(source), undefined, source);
    assert.deepEqual(requests, []);
  });

  await t.test("classic body images parse only with the image option and round-trip", async () => {
    const version = "10000000-0000-4000-8000-0000000000aa";
    const withImages = source => page.evaluate(value => window.richHTML.parse(value, {images: true}), source);
    const source = 'Intro\n<figure>\n  <img data-version-id="' + version.toUpperCase() + '" alt="Seed &amp; packet" />\n  <figcaption>Spring sowing</figcaption>\n</figure>\nTail';
    const doc = await withImages(source);
    assert.deepEqual(doc, {type: "doc", content: [
      {type: "paragraph", content: [{type: "text", text: "Intro"}]},
      {type: "image", attrs: {versionID: version, alt: "Seed & packet", caption: "Spring sowing", decorative: false}},
      {type: "paragraph", content: [{type: "text", text: "Tail"}]},
    ]});
    // Brackets and line breaks in the texts are escaped, so they never read as shortcodes.
    doc.content[1].attrs.caption = "Spring [sowing]\nrow 2";
    const html = await page.evaluate(value => window.richHTML.format(value), doc);
    assert.equal(html, '<p>Intro</p><figure><img data-version-id="' + version + '" alt="Seed &amp; packet"><figcaption>Spring &#91;sowing&#93;&#10;row 2</figcaption></figure><p>Tail</p>');
    assert.deepEqual(await withImages(html), doc);
    const decorative = '<figure><img data-version-id="' + version + '" alt="" role="presentation"></figure>';
    assert.deepEqual(await withImages(decorative), {type: "doc", content: [{type: "image", attrs: {versionID: version, alt: "", caption: "", decorative: true}}]});
    assert.equal(await page.evaluate(value => window.richHTML.format(value), await withImages(decorative)), decorative);
    // Rich HTML fields keep rejecting images.
    assert.equal(await read(html), undefined);
    for (const invalid of [
      '<figure><img data-version-id="not-a-version" alt=""></figure>',
      '<figure><img alt="No version"></figure>',
      '<figure><img data-version-id="' + version + '"></figure>',
      '<figure><img data-version-id="' + version + '" alt="Text" role="presentation"></figure>',
      '<figure><img data-version-id="' + version + '" alt="" src="/x.jpg"></figure>',
      '<figure><img data-version-id="' + version + '" alt="" alt=""></figure>',
      '<figure><img data-version-id="' + version + '" alt=""><figcaption><b>Bold</b></figcaption></figure>',
      '<figure class="wide"><img data-version-id="' + version + '" alt=""></figure>',
      '<blockquote><figure><img data-version-id="' + version + '" alt=""></figure></blockquote>',
      '<ul><li><figure><img data-version-id="' + version + '" alt=""></figure></li></ul>',
      '<p><figure><img data-version-id="' + version + '" alt=""></figure></p>',
      '<figure><img data-version-id="' + version + '" alt="' + "a".repeat(2049) + '"></figure>',
    ]) assert.equal(await withImages(invalid), undefined, invalid);
    assert.deepEqual(requests, []);
  });

  await t.test("bounded input bytes, nodes, and nesting", async () => {
    assert.equal(await read("x".repeat(262145)), undefined);
    assert.equal(await read("🙂".repeat(65537)), undefined);
    assert.equal(await read("<br>".repeat(8192)), undefined);
    assert.equal(await read("<strong>".repeat(10000)), undefined);
    const wrapQuotes = (depth, body) => "<blockquote>".repeat(depth) + body + "</blockquote>".repeat(depth);
    assert.ok(await read(wrapQuotes(31, "<p>Text</p>")));
    assert.equal(await read(wrapQuotes(31, "<p><strong>Text</strong></p>")), undefined);
    assert.equal(await read(wrapQuotes(32, "<p>Text</p>")), undefined);
  });
});
