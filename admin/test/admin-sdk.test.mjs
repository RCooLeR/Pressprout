import assert from "node:assert/strict";
import test from "node:test";
import { build } from "esbuild";
import { fileURLToPath } from "node:url";
import { setImmediate as turn } from "node:timers/promises";
import { readFile } from "node:fs/promises";
import { createRequire } from "node:module";

const result = await build({
  bundle: true,
  format: "esm",
  platform: "node",
  write: false,
  stdin: {
    contents: 'export * from "./admin-extension-state";export * from "./admin-extension-client";',
    resolveDir: fileURLToPath(new URL("../src", import.meta.url)),
  },
});
const sdk = await import("data:text/javascript;base64," + Buffer.from(result.outputFiles[0].text).toString("base64"));
const owner = { ID: "commerce.catalog", Version: "0.1.0", Digest: "a".repeat(64) };
const site = "21000000-0000-4000-8000-000000000001",
  actor = "21000000-0000-4000-8000-000000000002",
  record = "21000000-0000-4000-8000-000000000003";
const aggregate = "commerce.catalog.products", command = "commerce.catalog.save-product";
const view = {
  id: "commerce.catalog.inspector",
  version: 1,
  title: { en: "Inspector" },
  aggregates: [aggregate],
  commands: [command],
};
const extension = { owner, widgets: [], views: [view] };
const state = {
  siteId: site,
  actorId: actor,
  modules: [{ package: owner, generation: "3", aggregates: [aggregate], commands: [{ id: command, aggregate }] }],
};
const catalog = { site_id: site, user_id: actor, modules: state.modules };
const response = (body, status = 200) =>
  new Response(JSON.stringify(body), { status, headers: { "Content-Type": "application/json" } });

test("draft memory is bounded and scoped to exact site, actor and package", () => {
  const drafts = new sdk.ScopedDrafts(), key = drafts.key(state, owner, view.id);
  const value = { amount: "9007199254740993", nested: { text: "unchanged" } };
  drafts.set(key, value);
  value.nested.text = "mutated";
  assert.equal(drafts.get(key).value.nested.text, "unchanged");
  assert.equal(drafts.get(drafts.key({ ...state, actorId: record }, owner, view.id)).value, null);
  assert.equal(drafts.get(drafts.key(state, { ...owner, Digest: "b".repeat(64) }, view.id)).value, null);
  assert.throws(() => drafts.set(key, "x".repeat(drafts.maxEntryBytes)), /memory limit/);
  assert.equal(drafts.get(key).value.amount, "9007199254740993");
  for (let index = 1; index < drafts.maxEntries; index++) drafts.set(key + index, { index });
  assert.throws(() => drafts.set(key + "overflow", {}), /memory limit/);
  assert.equal(drafts.get(key).dirty, true);
  drafts.dispose();
  assert.equal(drafts.anyDirty(), false);
});

test("namespaces and exact operation IDs are validated independently of prefixes", () => {
  assert.doesNotThrow(() =>
    sdk.validateOptions({ manifest: { api: "pressprout.admin", version: 1, extensions: [extension] } })
  );
  assert.throws(() =>
    sdk.validateOptions({
      manifest: {
        api: "pressprout.admin",
        version: 1,
        extensions: [{ ...extension, views: [{ ...view, id: "another.module.inspector" }] }],
      },
    })
  );
  const immutable = sdk.validateOptions({ manifest: { api: "pressprout.admin", version: 1, extensions: [extension] } });
  assert.throws(() => {
    immutable.extensions[0].owner.Digest = "b".repeat(64);
  }, TypeError);
  assert.throws(() =>
    sdk.validateOptions({
      manifest: {
        api: "pressprout.admin",
        version: 1,
        scripts: ["https://invalid.example/script.js"],
        extensions: [extension],
      },
    })
  );
  assert.equal(sdk.operationAllowed(extension, view, state.modules[0], command, true), true);
  assert.equal(sdk.operationAllowed(extension, view, state.modules[0], command + "-other", true), false);
  assert.equal(
    sdk.operationAllowed(
      extension,
      view,
      { ...state.modules[0], package: { ...owner, Digest: "b".repeat(64) } },
      command,
      true,
    ),
    false,
  );
});

test("an optional extension section is closed and bounded, and lists its views in declared order", () => {
  const options = (section, views = [view]) => ({
    manifest: {
      api: "pressprout.admin",
      version: 1,
      extensions: [{ ...extension, views, ...(section === undefined ? {} : { section }) }],
    },
  });
  // Without a section the views stay under Tools, as before.
  assert.deepEqual(sdk.extensionMenu(sdk.validateOptions(options()).extensions[0], "en"), {
    sections: [],
    entries: [{ section: "tools", screen: view.id, order: 50 }],
  });
  const second = { ...view, id: "commerce.catalog.followers", title: { en: "Followers" } };
  const declared = sdk.validateOptions(
    options({ title: { en: "Technical statistics", uk: "Технічна статистика" }, icon: "analytics", order: 76 }, [
      second,
      view,
    ]),
  );
  assert.throws(() => {
    declared.extensions[0].section.order = 1;
  }, TypeError);
  const menu = sdk.extensionMenu(declared.extensions[0], "uk-UA");
  assert.deepEqual(menu.sections, [{
    id: "ext:commerce.catalog",
    label: { catalog: { "Технічна статистика": "Технічна статистика" }, key: "Технічна статистика" },
    icon: "analytics",
    order: 76,
  }]);
  assert.deepEqual(menu.entries.map((entry) => [entry.section, entry.screen, entry.label]), [
    ["ext:commerce.catalog", second.id, undefined],
    ["ext:commerce.catalog", view.id, undefined],
  ]);
  assert.ok(menu.entries[0].order < menu.entries[1].order);
  const defaults = sdk.extensionMenu(sdk.validateOptions(options({ title: { en: "Commerce" } })).extensions[0], "de");
  assert.deepEqual(
    [defaults.sections[0].label.key, defaults.sections[0].icon, defaults.sections[0].order],
    ["Commerce", sdk.defaultSectionIcon, sdk.defaultSectionOrder],
  );
  for (
    const section of [
      null,
      [],
      "Commerce",
      {},
      { title: "Commerce" },
      { title: [] },
      { title: { uk: "Статистика" } },
      { title: { en: "x".repeat(65) } },
      { title: { en: "Stats" }, href: "https://invalid.example/stats" },
      { title: { en: "Stats" }, icon: "https://invalid.example/icon.svg" },
      { title: { en: "Stats" }, icon: "constructor" },
      { title: { en: "Stats" }, icon: ["plug"] },
      { title: { en: "Stats" }, order: 0 },
      { title: { en: "Stats" }, order: 1000 },
      { title: { en: "Stats" }, order: Number.NaN },
      { title: { en: "Stats" }, order: "76" },
    ]
  ) {
    assert.throws(() => sdk.validateOptions(options(section)), Error, JSON.stringify(section));
  }
});

test("SDK sends exact context through the operation, preserving draft on stale identity and generation", async () => {
  const prior = globalThis.fetch;
  const drafts = new sdk.ScopedDrafts(), key = drafts.key(state, owner, view.id);
  drafts.set(key, { amount: "991337" });
  const calls = [], failures = [];
  const client = sdk.viewClient(extension, view, state, () => {}, (problem) => failures.push(problem.code));
  try {
    globalThis.fetch = async (url, options) => {
      calls.push({ url, options });
      if (url.endsWith("/modules/admin")) return response(catalog);
      assert.equal(options.headers["X-Pressprout-Module-Package"], sdk.packageHeader(owner));
      assert.equal(options.headers["X-Pressprout-Module-Context"], `${site}/${actor}/3`);
      assert.equal(options.credentials, "same-origin");
      return response({ detail: "private_supplier_cost_minor=991337" }, 412);
    };
    await assert.rejects(
      client.run(command, {
        recordId: record,
        requestId: actor,
        expectedVersion: "9007199254740993",
        payload: { amount: "9007199254740993" },
      }),
      (error) => error.code === "conflict" && !error.message.includes("991337"),
    );
    assert.equal(calls.length, 2);
    assert.match(calls[1].options.body, /"expected_version":9007199254740993/);
    assert.equal(drafts.get(key).value.amount, "991337");
    assert.equal(drafts.get(key).dirty, true);
    globalThis.fetch = async () => response({ ...catalog, modules: [{ ...state.modules[0], generation: "5" }] });
    await assert.rejects(client.read(aggregate, record), (error) => error.code === "module-changed");
    globalThis.fetch = async () => response({ ...catalog, user_id: record });
    await assert.rejects(client.read(aggregate, record), (error) => error.code === "unauthorized");
    assert.deepEqual(failures, ["conflict", "module-changed", "unauthorized"]);
  } finally {
    globalThis.fetch = prior;
  }
});

test("bounded client rejects oversized responses, missing commands, malformed catalog and cancellation", async () => {
  const prior = globalThis.fetch;
  try {
    globalThis.fetch = async () => response({ value: "x".repeat(1 << 20) });
    await assert.rejects(sdk.boundedRequest("/modules/admin"), (error) => error.code === "invalid");
    globalThis.fetch = async () => response({ ...catalog, modules: [...catalog.modules, ...catalog.modules] });
    await assert.rejects(sdk.loadUIState(), (error) => error.code === "invalid");
    globalThis.fetch = async () => response(catalog);
    const client = sdk.viewClient(extension, view, state, () => {}, () => {});
    await assert.rejects(
      client.run(command + "-other", { recordId: record, requestId: actor, expectedVersion: "0", payload: {} }),
      (error) => error.code === "undeclared-operation",
    );
    const cancelled = new AbortController();
    cancelled.abort();
    globalThis.fetch = async (_url, { signal }) => {
      assert.equal(signal.aborted, true);
      throw new DOMException("Cancelled", "AbortError");
    };
    await assert.rejects(sdk.loadUIState(cancelled.signal), (error) => error.code === "aborted");
  } finally {
    globalThis.fetch = prior;
  }
});

test("one workflow deadline aborts a pending operation, rejects duplicate calls and permits explicit retry", async (t) => {
  const prior = globalThis.fetch;
  let operationSignal, calls = 0;
  t.mock.timers.enable({ apis: ["setTimeout"] });
  try {
    globalThis.fetch = (url, { signal }) => {
      calls++;
      if (url.endsWith("/modules/admin")) {
        return new Promise((resolve) => setTimeout(() => resolve(response(catalog)), 10000));
      }
      operationSignal = signal;
      return new Promise((_resolve, reject) =>
        signal.addEventListener("abort", () => reject(new DOMException("Cancelled", "AbortError")), { once: true })
      );
    };
    const client = sdk.viewClient(extension, view, state, () => {}, () => {});
    const pending = client.read(aggregate, record);
    const rejected = assert.rejects(pending, (error) => error.code === "timeout");
    t.mock.timers.tick(10000);
    await turn();
    assert.equal(calls, 2);
    assert.equal(operationSignal.aborted, false);
    await assert.rejects(client.read(aggregate, record), (error) => error.code === "busy");
    assert.equal(calls, 2, "duplicate call issued another request");
    t.mock.timers.tick(5000);
    await rejected;
    assert.equal(operationSignal.aborted, true);
    globalThis.fetch = async (url) =>
      url.endsWith("/modules/admin")
        ? response(catalog)
        : response({ record_id: record, version: 1, private_data: {}, public_data: {} });
    assert.equal((await client.read(aggregate, record)).version, "1");
  } finally {
    t.mock.timers.reset();
    globalThis.fetch = prior;
  }
});

test("command submission is snapshotted before asynchronous catalog refresh", async () => {
  const prior = globalThis.fetch;
  let release, submitted;
  try {
    globalThis.fetch = async (url, options) => {
      if (url.endsWith("/modules/admin")) {
        return new Promise((resolve) => {
          release = () => resolve(response(catalog));
        });
      }
      submitted = JSON.parse(options.body);
      return response({ request_id: actor, record_id: record, version: 1, purged: false, command, package: owner });
    };
    const client = sdk.viewClient(extension, view, state, () => {}, () => {});
    const request = {
      recordId: record,
      requestId: actor,
      expectedVersion: "0",
      payload: { amount: "9007199254740993" },
    };
    const pending = client.run(command, request);
    request.payload.amount = "changed";
    request.requestId = record;
    release();
    assert.equal((await pending).requestId, actor);
    assert.equal(submitted.request_id, actor);
    assert.equal(submitted.payload.amount, "9007199254740993");
  } finally {
    globalThis.fetch = prior;
  }
});

test("permission-denied widgets render no fallback value and SDK framework messages cover all desk locales", async () => {
  const bundled = await build({
    bundle: true,
    format: "cjs",
    platform: "node",
    write: false,
    jsx: "automatic",
    define: { "process.env.NODE_ENV": '"production"' },
    stdin: {
      contents: `
    import {createElement} from "react";import {renderToStaticMarkup} from "react-dom/server";
    import {AdminWidget} from "./admin-extension-runtime";
    export function denied(){return renderToStaticMarkup(createElement(AdminWidget,{id:"commerce.catalog.value",kind:"text",label:"Denied",value:"private-not-authorized",onChange(){throw Error("denied callback")}}));}
  `,
      resolveDir: fileURLToPath(new URL("../src", import.meta.url)),
    },
  });
  const module = { exports: {} };
  new Function("module", "exports", "require", bundled.outputFiles[0].text)(
    module,
    module.exports,
    createRequire(import.meta.url),
  );
  assert.equal(module.exports.denied(), "");
  const locales = JSON.parse(await readFile(new URL("../src/desk-locales.json", import.meta.url), "utf8"));
  assert.equal(locales.length + 1, 30, "English source plus shipped catalogs");
  const messages = [
    "Loading installed extensions…",
    "Could not load installed extensions.",
    "This extension view is unavailable.",
    "Your unsaved draft remains in this tab.",
    "Refresh extension availability",
    "The operation did not complete. Review your preserved draft before trying again.",
    "The operation timed out. Your draft was preserved. Try again when ready.",
    "This record changed. Your draft was preserved. Review it before trying again.",
  ];
  for (const locale of locales) {
    const catalog = JSON.parse(await readFile(new URL(`../src/locales/${locale}.json`, import.meta.url), "utf8"));
    assert.deepEqual(Object.keys(catalog["admin-extensions"]).sort(), [...messages].sort(), locale);
    assert.ok(
      Object.values(catalog["admin-extensions"]).every((value) => typeof value === "string" && value.trim()),
      locale,
    );
  }
});

test("aggregate listing advances empty pages only when requested and rejects private or malformed rows", async () => {
  const prior = globalThis.fetch, calls = [];
  const client = sdk.viewClient(extension, view, state, () => {}, () => {});
  try {
    globalThis.fetch = async (url, options) => {
      calls.push({url, options});
      if (url.endsWith("/modules/admin")) return response(catalog);
      if (url.includes("after=")) return response({items:[{record_id:record,version:1,public_data:{currency:"UAH"}}]});
      return response({items:[],next_cursor:"opaque_1"});
    };
    const first = await client.list(aggregate);
    assert.equal(first.items.length, 0);
    assert.equal(first.nextCursor, "opaque_1");
    assert.equal(calls.length, 2);
    const second = await client.list(aggregate, {after:first.nextCursor, limit:2});
    assert.equal(second.items[0].recordId, record);
    assert.equal(second.items[0].version, "1");
    assert.equal(calls.length, 4);
    globalThis.fetch = async (url) => url.endsWith("/modules/admin") ? response(catalog) : response({items:[{record_id:record,version:1,public_data:{},private_data:{cost:"991337"}}]});
    await assert.rejects(client.list(aggregate), (error) => error.code === "invalid");
    await assert.rejects(client.list(aggregate, {limit:11}), (error) => error.code === "invalid");
  } finally { globalThis.fetch = prior; }
});

test("aggregate list snapshots cursor before asynchronous context refresh", async () => {
  const prior = globalThis.fetch;
  let release, requested;
  const client = sdk.viewClient(extension, view, state, () => {}, () => {});
  try {
    globalThis.fetch = async (url) => {
      if (url.endsWith("/modules/admin")) return await new Promise((resolve) => { release = () => resolve(response(catalog)); });
      requested = url;
      return response({items:[]});
    };
    const options = {limit:2, after:"original"};
    const pending = client.list(aggregate, options);
    options.after = "changed";
    options.limit = 9;
    release();
    await pending;
    assert.match(requested, /limit=2/);
    assert.match(requested, /after=original/);
  } finally { globalThis.fetch = prior; }
});

test("example commerce manifest passes runtime validation", async () => {
  const {commerceManifest} = await import("../examples/commerce-manifest.mjs");
  assert.doesNotThrow(() => sdk.validateOptions({manifest: commerceManifest({modules:[{package:owner}]})}));
});
