import assert from "node:assert/strict";
import test from "node:test";
import {fileURLToPath} from "node:url";
import {readFile} from "node:fs/promises";
import {build} from "esbuild";

async function loadHelpers() {
  const {outputFiles} = await build({
    bundle: true,
    format: "esm",
    platform: "browser",
    write: false,
    jsx: "automatic",
    define: {"process.env.NODE_ENV": '"production"'},
    stdin: {
      contents: `export {articlePermissions, showBodylessNotice} from "./article";
        export {classifyRevisionMetadata} from "./history";`,
      resolveDir: fileURLToPath(new URL("../src/", import.meta.url)),
      loader: "tsx",
    },
  });
  return import("data:text/javascript;base64," + Buffer.from(outputFiles[0].text).toString("base64"));
}

test("articlePermissions respects per-article flags and falls back to session capabilities", async () => {
  const {articlePermissions, showBodylessNotice} = await loadHelpers();
  const fullSession = {capabilities: ["content", "publish", "seo"]};
  const viewSession = {capabilities: ["view"]};

  // Explicit per-article read-only flags override broader session capabilities.
  assert.deepEqual(
    articlePermissions(fullSession, {can_edit: false, can_publish: false, can_edit_seo: false}),
    {canEditArticle: false, canPublishArticle: false, canEditSEOArticle: false},
  );

  // Explicit per-article allow flags take precedence over narrower session capabilities.
  assert.deepEqual(
    articlePermissions(viewSession, {can_edit: true, can_publish: false, can_edit_seo: true}),
    {canEditArticle: true, canPublishArticle: false, canEditSEOArticle: true},
  );

  // Missing flags fall back to session capabilities, and new drafts use session capabilities.
  assert.deepEqual(
    articlePermissions(fullSession, {}),
    {canEditArticle: true, canPublishArticle: true, canEditSEOArticle: true},
  );
  assert.deepEqual(
    articlePermissions(viewSession, null),
    {canEditArticle: false, canPublishArticle: false, canEditSEOArticle: false},
  );

  // Bodyless notice stays hidden before a new translation draft exists.
  assert.equal(showBodylessNotice(true, null, {content_id: "src-1"}), false);
  assert.equal(showBodylessNotice(true, {content_id: "draft-1"}, {content_id: "src-1"}), true);
  assert.equal(showBodylessNotice(true, null, null), true);
  assert.equal(showBodylessNotice(false, null, null), false);
});

test("revision comparison classifies changed vs unchanged metadata and puts content diffs first", async () => {
  const {classifyRevisionMetadata} = await loadHelpers();
  const earlier = {
    title: "Old headline",
    slug: "same-slug",
    layout_key: "standard",
    schema_version: 4,
  };
  const other = {
    title: "New headline",
    slug: "same-slug",
    layout_key: "standard",
    schema_version: 4,
  };
  assert.deepEqual(classifyRevisionMetadata(earlier, other, "img-1", "img-1"), {
    changed: ["title"],
    unchanged: ["slug", "layout", "featuredImage", "schemaVersion"],
  });

  // Verify BodyChanges and FieldChanges are rendered above the metadata <dl> and Unchanged details fold.
  const source = await readFile(new URL("../src/history.tsx", import.meta.url), "utf8");
  const bodyIdx = source.indexOf("<BodyChanges");
  const fieldIdx = source.indexOf("<FieldChanges");
  const changedDlIdx = source.indexOf("{meta.changed.length > 0 && <dl>");
  const unchangedDetailsIdx = source.indexOf('className="ps-history-unchanged"');
  assert.ok(bodyIdx > 0 && fieldIdx > bodyIdx, "BodyChanges should precede FieldChanges");
  assert.ok(changedDlIdx > fieldIdx, "Content diffs should precede changed metadata <dl>");
  assert.ok(unchangedDetailsIdx > changedDlIdx, "Unchanged details should follow changed metadata");
});
