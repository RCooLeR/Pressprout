import assert from "node:assert/strict";
import test from "node:test";
import {fileURLToPath} from "node:url";
import {build} from "esbuild";
import {chromium} from "playwright";

test("ACF visual editing enforces serialization limits without replacing state", async t => {
  const {outputFiles} = await build({
    stdin: {
      contents: [
        'import {createRoot} from "react-dom/client";',
        'import {createElement, useState} from "react";',
        'import {getSchema} from "@tiptap/core";',
        'import {RichHTMLField} from "./rich-html-field";',
        'import {richHTMLFieldExtensions} from "./rich-extensions";',
        'import {richHTMLLimitProblem} from "./rich-html-limit";',
        'window.nodeProblem = count => {',
        '  const schema = getSchema(richHTMLFieldExtensions);',
        '  const breaks = Array.from({length: count}, () => schema.nodes.hardBreak.create());',
        '  return richHTMLLimitProblem(schema.node("doc", null, [schema.node("paragraph", null, breaks)]));',
        '};',
        'window.mount = source => createRoot(document.body).render(createElement(Fixture, {source}));',
        'function Fixture({source}) {',
        '  const [value, setValue] = useState(source);',
        '  return createElement(RichHTMLField, {label:"Story", source:value, disabled:false,',
        '    onChange(next) { window.saved = next; window.changes++; setValue(next); }});',
        '}',
      ].join("\n"),
      resolveDir: fileURLToPath(new URL("../src", import.meta.url)),
    },
    jsx: "automatic",
    bundle: true,
    write: false,
  });
  const browser = await chromium.launch({
    channel: process.env.PRESSPROUT_BROWSER_CHANNEL || "msedge",
    args: ["--no-proxy-server"],
  });
  t.after(() => browser.close());
  const setup = async source => {
    const page = await browser.newPage();
    await page.addScriptTag({content: outputFiles[0].text});
    await page.evaluate(html => {
      window.saved = html;
      window.changes = 0;
      window.mount(html);
    }, source);
    await page.getByRole("button", {name: "Story", exact: true}).click();
    const input = page.getByRole("textbox", {name: "Story", exact: true});
    await input.waitFor();
    return {page, input};
  };
  const status = page => page.locator('[role="status"]').filter({hasText: "Try a smaller edit"});
  const select = (input, start, end = start) => input.evaluate(async (element, {start, end}) => {
    const walker = document.createTreeWalker(element, NodeFilter.SHOW_TEXT);
    const node = walker.nextNode();
    window.getSelection().setBaseAndExtent(node, start, node, end);
    await new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve)));
  }, {start, end});
  const paste = (input, text) => input.evaluate((element, data) => {
    const clipboardData = new DataTransfer();
    clipboardData.setData("text/plain", data);
    element.dispatchEvent(new ClipboardEvent("paste", {bubbles: true, cancelable: true, clipboardData}));
  }, text);
  const changeCount = page => page.evaluate(() => window.changes);
  const sourceMode = page => page.getByRole("button", {name: "HTML source", exact: true});

  await t.test("typing and paste at the byte limit preserve selection and undo", async t => {
    const byteBudget = 256 * 1024;
    const text = "x".repeat(byteBudget - 8);
    const {page, input} = await setup("<p>" + text + "</p>");
    t.after(() => page.close());
    await page.keyboard.type("a");
    await page.waitForFunction(() => window.changes === 1);
    const firstEdit = await page.evaluate(() => window.saved);
    const caret = await page.evaluate(() => window.getSelection().anchorOffset);
    assert.equal(firstEdit.length, byteBudget);
    assert.equal(firstEdit[2 + caret], "a");
    await page.keyboard.type("b");
    await status(page).waitFor();
    assert.match(await status(page).textContent(), /256 KiB/);
    assert.equal(await changeCount(page), 1);
    assert.deepEqual(await input.evaluate(el => [el.textContent.includes("b"), window.getSelection().anchorOffset]), [false, caret]);

    const from = caret + 8;
    await select(input, from, from + 3);
    await paste(input, "&");
    await page.waitForFunction(() => window.getSelection().toString() === "xxx");
    assert.equal(await changeCount(page), 1);
    assert.equal(await status(page).isVisible(), true);
    await paste(input, "ok");
    await page.waitForFunction(() => window.changes === 2);
    assert.equal(await status(page).count(), 0);
    const secondEdit = firstEdit.slice(0, 3 + from) + "ok" + firstEdit.slice(6 + from);
    assert.equal(await page.evaluate(() => window.saved), secondEdit);
    await page.getByRole("button", {name: "Undo", exact: true}).click();
    await page.waitForFunction(() => window.changes === 3);
    assert.equal(await page.evaluate(() => window.saved), firstEdit);
    await page.getByRole("button", {name: "Redo", exact: true}).click();
    await page.waitForFunction(() => window.changes === 4);
    assert.equal(await page.evaluate(() => window.saved), secondEdit);
    await sourceMode(page).click();
    assert.equal(await page.getByRole("textbox", {name:"Story · HTML source"}).inputValue(), secondEdit);
  });

  await t.test("HTML tag depth includes marks and wrapped list labels", async t => {
    const source = (wrap => "<blockquote>".repeat(28) + "<ul><li>" + wrap + "</li></ul>" + "</blockquote>".repeat(28));
    for (const wrapped of [false, true]) {
      const label = "<em>x</em>";
      const {page, input} = await setup(source(wrapped ? "<p>" + label + "</p>" : label));
      t.after(() => page.close());
      await select(input, 0, 1);
      await page.getByRole("button", {name: "Bold", exact: true}).click();
      if (!wrapped) {
        await page.waitForFunction(() => window.changes === 1);
        assert.match(await page.evaluate(() => window.saved), /<li><strong><em>x<\/em><\/strong><\/li>/);
        await page.getByRole("button", {name: "Code", exact: true}).click();
      }
      await status(page).waitFor();
      assert.match(await status(page).textContent(), /32 levels/);
      assert.equal(await changeCount(page), wrapped ? 0 : 1);
      assert.equal(await page.evaluate(() => window.getSelection().toString()), "x");
      await paste(input, "xy");
      await page.waitForFunction(before => window.changes > before, wrapped ? 0 : 1);
      assert.equal(await status(page).count(), 0);
      assert.equal(await input.textContent(), "xy");
    }
  });

  await t.test("node budget counts inline breaks and their paragraph", async t => {
    const {page} = await setup("<p>x</p>");
    t.after(() => page.close());
    assert.deepEqual(await page.evaluate(() => [window.nodeProblem(8191), window.nodeProblem(8192)]),
      ["", "The field would exceed 8,192 content nodes."]);
  });

  await t.test("undo can restore admitted raw HTML whose escaped form exceeds the byte budget", async t => {
    const raw = "<p>" + '"'.repeat(45_000) + "</p>";
    const {page, input} = await setup(raw);
    t.after(() => page.close());
    await select(input, 0, 45_000);
    await paste(input, "Short");
    await page.waitForFunction(() => window.saved === "<p>Short</p>");
    await page.getByRole("button", {name: "Undo", exact: true}).click();
    await page.waitForFunction(source => window.saved === source, raw);
    assert.equal(await status(page).count(), 0);
  });
});
