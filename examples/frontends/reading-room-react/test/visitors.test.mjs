import assert from "node:assert/strict";
import test from "node:test";
import { build } from "esbuild";

const bundle = await build({ entryPoints: ["src/visitors.ts"], bundle: true, write: false, format: "esm", platform: "node" });
const visitor = await import(`data:text/javascript;base64,${Buffer.from(bundle.outputFiles[0].contents).toString("base64")}`);
const base = "https://cms.example", field = "abcdef00-abcd-4abc-8abc-abcdefabcdef";
const form = { key: "survey", title: "Survey", locale: "en", version: "9223372036854775807",
  hosted_url: base + "/_pressprout/forms/survey", submit_url: base + "/_pressprout/forms/survey",
  fields: [{ id: field, label: "Answer", kind: "text", required: true, conditional: false, multiple: false, max_bytes: 16384, options: [] }] };
const thread = { content_id: field, title: "Thread", locale: "en", canonical_url: base + "/story",
  hosted_url: base + "/_pressprout/discussion/" + field, feed_url: base + "/_pressprout/discussion/" + field + "/feed.rss", open: true, items: [] };
function prepared(draft, value = "First answer") { return visitor.prepareForm(base, form, draft.id, { [field]: value }) }
function answer(command, status = 200, body = undefined, media = visitor.formMedia, headers = {}) {
  return new Response(body ?? JSON.stringify({ receipt: command.id }), { status, headers: { "Content-Type": media, ...headers } });
}

test("visitor definitions pin command origin/path and retain exact versions and optional character limits", () => {
  const value = visitor.parseForm(form, base, "survey");
  assert.equal(value.version, "9223372036854775807");
  assert.equal(Object.hasOwn(value.fields[0], "max_length"), false);
  for (const url of ["https://evil.example/_pressprout/forms/survey", base + "/api/v1/session", base + "/_pressprout/forms/survey?x=1", "https://user@cms.example/_pressprout/forms/survey"]) {
    assert.throws(() => visitor.parseForm({ ...form, submit_url: url }, base, "survey"));
  }
  for (const version of ["01", "0", "9223372036854775808", 9223372036854775807]) assert.throws(() => visitor.parseForm({ ...form, version }, base, "survey"));
  assert.throws(() => visitor.parseForm({ ...form, fields: [{ ...form.fields[0], max_length: 0 }] }, base, "survey"));
  assert.throws(() => visitor.parseForm({ ...form, fields: [form.fields[0], form.fields[0]] }, base, "survey"));
});

test("form values retain integer/decimal/false/empty-choice strings and repeated list tokens", () => {
  const ids = Array.from({ length: 4 }, () => crypto.randomUUID());
  const fields = [
    { ...form.fields[0], id: ids[0], kind: "integer" },
    { ...form.fields[0], id: ids[1], kind: "decimal" },
    { ...form.fields[0], id: ids[2], kind: "boolean" },
    { ...form.fields[0], id: ids[3], kind: "json", multiple: true, options: [{ value: "", label: "None" }, { value: "mail", label: "By mail" }] },
  ];
  const command = visitor.prepareForm(base, { ...form, fields }, crypto.randomUUID(), {
    [ids[0]]: "9223372036854775807", [ids[1]]: "12345678901234567890123456.123456789012", [ids[2]]: "false", [ids[3]]: ["", "mail"],
  });
  const values = new URLSearchParams(command.body);
  assert.equal(values.get(ids[0]), "9223372036854775807");
  assert.equal(values.get(ids[1]), "12345678901234567890123456.123456789012");
  assert.equal(values.get(ids[2]), "false");
  assert.deepEqual(values.getAll(ids[3] + "[]"), ["", "mail"]);
  assert.equal(values.get("version"), "9223372036854775807");
  assert(Object.isFrozen(command));
});

test("Unicode codepoints and native JSON escaping enforce independent character and UTF8 byte limits", () => {
  const limited = { ...form, fields: [{ ...form.fields[0], max_length: 1 }] };
  assert.equal(visitor.characterCount("😀"), 1);
  assert.equal(visitor.utf8Bytes("😀"), 4);
  visitor.prepareForm(base, limited, crypto.randomUUID(), { [field]: "😀" });
  assert.throws(() => visitor.prepareForm(base, limited, crypto.randomUUID(), { [field]: "😀😀" }));
  assert.throws(() => visitor.prepareForm(base, form, crypto.randomUUID(), { [field]: "\u0800".repeat(6000) }));
  assert.throws(() => visitor.prepareForm(base, form, crypto.randomUUID(), { [field]: "\ud800" }));
  const choice = "<".repeat(3000);
  const multiple = { ...form, fields: [{ ...form.fields[0], multiple: true, kind: "json", options: [{ value: choice, label: "Escaped token" }] }] };
  assert(JSON.stringify([choice]).length < 16384);
  assert.throws(() => visitor.prepareForm(base, multiple, crypto.randomUUID(), { [field]: [choice] }));
  const conditional = { ...form, fields: [{ ...form.fields[0], required: false, conditional: true }] };
  visitor.prepareForm(base, conditional, crypto.randomUUID(), {});
});

test("discussion codecs never invent a hidden or unnamed parent and preserve reply strings", () => {
  const parent = crypto.randomUUID(), id = crypto.randomUUID();
  const page = visitor.parseDiscussion({ ...thread, items: [{ id, url: thread.hosted_url + "/comments/" + id, author_name: "Reader", body: "<script>plain text</script>", kind: "comment", created_at: "2026-12-04T10:00:00Z", parent_id: parent }] }, base, field);
  assert.equal(page.items[0].body, "<script>plain text</script>");
  assert.equal(Object.hasOwn(page.items[0], "parent_author"), false);
  const command = visitor.prepareDiscussion(base, thread, id, { author_name: " Visitor ", body: " First\r\nSecond ", parent_id: parent });
  const values = new URLSearchParams(command.body);
  assert.equal(values.get("body"), " First\r\nSecond ");
  assert.equal(values.get("parent_id"), parent);
  assert.throws(() => visitor.prepareDiscussion(base, { ...thread, open: false }, id, { author_name: "Reader", body: "Comment" }));
  assert.throws(() => visitor.prepareDiscussion(base, thread, id, { author_name: "😀".repeat(41), body: "Comment" }));
});

test("an uncertain result locks answers and explicit retry reuses the identical ID and encoded body", async () => {
  const saved = globalThis.fetch, draft = new visitor.VisitorDraft();
  const seen = [];
  draft.change(field, "Original private answer");
  globalThis.fetch = async (url, options) => {
    seen.push({ url: String(url), options });
    const command = { id: new URLSearchParams(options.body).get("submission_id") };
    return seen.length === 1 ? answer(command, 503, "temporarily unavailable", "text/plain") : answer(command);
  };
  try {
    await draft.deliver(() => visitor.prepareForm(base, form, draft.id, draft.values), new AbortController().signal);
    assert.equal(draft.state.kind, "uncertain");
    draft.change(field, "Must not replace original");
    assert.equal(draft.values[field], "Original private answer");
    await draft.deliver(() => { throw new Error("retry rebuilt a command") }, new AbortController().signal);
    assert.equal(draft.state.kind, "received");
    assert.equal(seen.length, 2);
    assert.equal(seen[0].options.body, seen[1].options.body);
    assert.equal(seen[0].options.credentials, "omit");
    assert.equal(seen[0].options.redirect, "error");
    assert.equal(seen[0].options.headers.Accept, visitor.formMedia);
    assert.equal(seen[0].options.headers.Authorization, undefined);
    assert.equal(seen[0].options.headers.Cookie, undefined);
    await draft.deliver(() => prepared(draft), new AbortController().signal);
    assert.equal(seen.length, 2, "confirmed state silently submitted again");
  } finally { globalThis.fetch = saved }
});

test("single flight and interrupted navigation preserve the command without accepting a stale response", async () => {
  const saved = globalThis.fetch, draft = new visitor.VisitorDraft(); let finish;
  const pending = new Promise((resolve) => { finish = resolve }); let count = 0;
  const command = prepared(draft);
  globalThis.fetch = async () => { count++; await pending; return answer(command) };
  try {
    const first = draft.deliver(() => command, new AbortController().signal);
    await draft.deliver(() => command, new AbortController().signal);
    assert.equal(count, 1);
    draft.interrupt(); finish(); await first;
    assert.equal(draft.state.kind, "uncertain");
    assert.equal(draft.prepared.body, command.body);
    globalThis.fetch = async () => answer(command);
    await draft.deliver(() => { throw new Error("interrupted retry rebuilt payload") }, new AbortController().signal);
    assert.equal(draft.state.kind, "received");
  } finally { globalThis.fetch = saved }
});

test("known validation keeps identity editable, throttling never automatically retries, and restart is deliberate", async () => {
  const saved = globalThis.fetch, savedNow = Date.now, draft = new visitor.VisitorDraft(); let now = savedNow(), calls = 0;
  const id = draft.id;
  Date.now = () => now;
  globalThis.fetch = async () => { calls++; return new Response("invalid", { status: calls === 1 ? 422 : 429, headers: { "Retry-After": "2" } }) };
  try {
    await draft.deliver(() => prepared(draft), new AbortController().signal);
    assert.equal(draft.state.kind, "invalid"); assert.equal(draft.editable, true);
    draft.change(field, "Edited answer"); assert.equal(draft.id, id);
    await draft.deliver(() => prepared(draft, draft.values[field]), new AbortController().signal);
    assert.equal(draft.state.kind, "limited");
    await draft.deliver(() => { throw new Error("retried before delay") }, new AbortController().signal);
    assert.equal(calls, 2); now += 2100;
    globalThis.fetch = async () => new Response("unavailable", { status: 404 });
    await draft.deliver(() => prepared(draft), new AbortController().signal);
    assert.equal(draft.state.kind, "unavailable"); assert(draft.prepared);
    assert.equal(draft.id, id);
    draft.restart(); assert.notEqual(draft.id, id); assert.deepEqual(draft.values, {});
  } finally { globalThis.fetch = saved; Date.now = savedNow }
});

test("malformed, wrong-identity or oversized success responses stay uncertain", async () => {
  const saved = globalThis.fetch, draft = new visitor.VisitorDraft(), command = prepared(draft);
  try {
    for (const body of ["not JSON", JSON.stringify({ receipt: crypto.randomUUID() }), " ".repeat(1025)]) {
      globalThis.fetch = async () => answer(command, 200, body);
      assert.equal((await visitor.sendVisitor(command, new AbortController().signal)).kind, "uncertain");
    }
    globalThis.fetch = async () => answer(command, 200, JSON.stringify({ receipt: command.id }), "text/html");
    assert.equal((await visitor.sendVisitor(command, new AbortController().signal)).kind, "uncertain");
  } finally { globalThis.fetch = saved }
});
