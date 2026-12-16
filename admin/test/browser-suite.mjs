import {globSync} from "node:fs";
import {basename, resolve} from "node:path";
import {run} from "node:test";
import {spec} from "node:test/reporters";

const files = [
  "test/editorial.mjs",
  "test/rich-html.mjs",
  "test/rich-html-limit.mjs",
  "test/ai-suggestions-browser.mjs",
  "test/ai-composition-browser.mjs",
  "test/media-preview-browser.mjs",
  "test/image-generations-browser.mjs",
  "test/article-image-generation-browser.mjs",
  "test/ai-media-browser.mjs",
  "test/ai-rich-browser.mjs",
  "test/ai-insertions-browser.mjs",
  "test/users-browser.mjs",
  "test/seo-drafts-browser.mjs",
  "test/external-artwork-browser.mjs",
  "test/article-password-browser.mjs",
  "test/classic-images-browser.mjs",
  "test/account-recovery-browser.mjs",
  "test/authenticator-browser.mjs",
  "test/media-rights-browser.mjs",
  "test/desk-language-browser.mjs",
  "test/rich-editor-language-browser.mjs",
  "test/workspace-chunk-browser.mjs",
  "test/themes-browser.mjs",
  "test/network-browser.mjs",
  "test/type-tools-browser.mjs",
  "test/seo-focus-browser.mjs",
  "test/reading-browser.mjs",
  "test/form-submissions-browser.mjs",
  "test/flexible-row-preview-browser.mjs",
  "test/download-terms-browser.mjs",
  "test/acf-body-review-browser.mjs",
  "test/sticky-post-browser.mjs",
  "test/module-actions-browser.mjs",
  "test/site-options-browser.mjs",
  "test/overview-browser.mjs",
  "test/menus-browser.mjs",
  "test/taxonomy-browser.mjs",
  "test/writing-surface-browser.mjs",
  "test/article-field-editors-browser.mjs",
  "test/optional-layout-browser.mjs",
  "test/article-library-browser.mjs",
  "test/editor-layout-browser.mjs",
  "test/content-packages-browser.mjs",
  "test/publication-layout-browser.mjs",
  "test/seo-layout-browser.mjs",
  "test/article-workflow-browser.mjs",
  ...globSync("test/*.browser.mjs"),
];
const pattern = process.argv[2] || process.env.PRESSPROUT_BROWSER_TEST_PATTERN;
const tests = run({files, concurrency: 3, testNamePatterns: pattern ? [new RegExp(pattern)] : undefined});
const results = {installed: {passed: 0, failed: 0}, mocked: {passed: 0, failed: 0}};
function record(data, outcome) {
  // Node also reports a pass for each file with zero matches. Some versions
  // give that placeholder a real line number (1), just like a named test.
  if (data.skip || data.todo || !data.file || data.details.type !== "test" ||
      resolve(data.name) === resolve(data.file)) return;
  const file = basename(data.file);
  const installed = file === "overview-live.browser.mjs" || (file === "editorial.mjs" && !data.name.endsWith(" [mocked]"));
  results[installed ? "installed" : "mocked"][outcome]++;
}
tests.on("test:pass", data => record(data, "passed"));
tests.on("test:fail", data => {
  record(data, "failed");
  process.exitCode = 1;
});
for await (const chunk of tests.compose(spec)) process.stdout.write(chunk);
for (const [kind, counts] of Object.entries(results)) {
  console.log(`${kind} browser cases: ${counts.passed} passed, ${counts.failed} failed`);
}
if (!process.exitCode && !results.installed.passed && !results.mocked.passed) {
  console.error("No browser cases executed" + (pattern ? ` for ${pattern}` : "") + ".");
  process.exitCode = 1;
}
