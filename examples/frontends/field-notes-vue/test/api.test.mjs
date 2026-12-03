import assert from "node:assert/strict";
import test from "node:test";
import { build } from "esbuild";
const result = await build({
  entryPoints: ["src/api.ts"],
  bundle: true,
  write: false,
  format: "esm",
  platform: "node",
});
const api = await import(
  `data:text/javascript;base64,${
    Buffer.from(result.outputFiles[0].contents).toString("base64")
  }`
);
test("public origin and links reject unsafe URLs", () => {
  assert.equal(api.origin("https://cms.example"), "https://cms.example");
  for (
    const bad of [
      "javascript:alert(1)",
      "https://user:pass@cms.example",
      "https://cms.example/path",
      "https://cms.example/?x=1",
    ]
  ) assert.throws(() => api.origin(bad));
  for (
    const bad of [
      "javascript:alert(1)",
      "data:text/html,x",
      "https://user@elsewhere.example/",
    ]
  ) assert.equal(api.link(bad, "https://cms.example"), undefined);
  assert.equal(
    api.localPath("https://cms.example/en/story", "https://cms.example"),
    "/en/story",
  );
  assert.equal(
    api.localPath("https://other.example/en/story", "https://cms.example"),
    undefined,
  );
  assert.equal(
    api.localPath("/en/story?q=1", "https://cms.example"),
    undefined,
  );
});
test("API requests are anonymous, scoped to origin and abortable", async () => {
  const old = globalThis.fetch, controller = new AbortController();
  let seen;
  globalThis.fetch = async (url, options) => {
    seen = { url: String(url), options };
    return { ok: true, json: async () => ({ ok: true }) };
  };
  try {
    assert.deepEqual(
      await api.read(
        "https://cms.example",
        api.api("content", { locale: "uk" }),
        controller.signal,
      ),
      { ok: true },
    );
    assert.equal(seen.options.credentials, "omit");
    assert.equal(seen.options.redirect, "error");
    assert.equal(seen.options.signal, controller.signal);
    assert.equal(new URL(seen.url).searchParams.get("locale"), "uk");
    await assert.rejects(() =>
      api.read(
        "https://cms.example",
        "https://evil.example/_pressprout/api/v1/site",
        controller.signal,
      )
    );
    await assert.rejects(() =>
      api.read("https://cms.example", "/api/v1/session", controller.signal)
    );
  } finally {
    globalThis.fetch = old;
  }
});

const localeBuild = await build({
  entryPoints: ["src/locale.ts"],
  bundle: true,
  write: false,
  format: "esm",
  platform: "node",
});
const locales = await import(
  `data:text/javascript;base64,${
    Buffer.from(localeBuild.outputFiles[0].contents).toString("base64")
  }`
);
test("language direction respects explicit scripts", () => {
  for (const locale of ["ar", "ar-Arab", "ku-Arab", "en-Hebr"]) {
    assert.equal(locales.isRightToLeft(locale), true, locale);
  }
  for (const locale of ["en", "ku", "ku-Latn", "ar-Latn"]) {
    assert.equal(locales.isRightToLeft(locale), false, locale);
  }
});

test("search pagination retains the query and exact type", () => {
  const url = new URL(api.contentPath("uk", "quiet words", "site/docs", "next+cursor"), "https://cms.example");
  assert.equal(url.pathname, "/_pressprout/api/v1/search");
  assert.deepEqual(Object.fromEntries(url.searchParams), { locale: "uk", limit: "12", q: "quiet words", type: "site/docs", after: "next+cursor" });
  assert.equal(new URL(api.contentPath("en", "", "site/docs"), "https://cms.example").pathname, "/_pressprout/api/v1/content");
});

test("public types follow all cursor pages", async () => {
  const old = globalThis.fetch;
  const seen = [];
  globalThis.fetch = async (url) => {
    const params = new URL(url).searchParams;
    seen.push(params.get("after"));
    return { ok: true, json: async () => params.has("after") ? { items: [{ selector: "site/b", label: "B" }] } : { items: [{ selector: "site/a", label: "A" }], next_cursor: "next" } };
  };
  try {
    assert.equal((await api.publicTypes("https://cms.example", "en", new AbortController().signal)).length, 2);
    assert.deepEqual(seen, [null, "next"]);
  } finally { globalThis.fetch = old; }
});
