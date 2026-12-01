import assert from "node:assert/strict";

// Runs against the independent packed React consumer and real compiled catalog,
// served by the native Go host in the owning integration test's disposable DB.
export async function exerciseNativeProductReference({ context, origin, product, host }) {
  const page = await context.newPage();
  page.setDefaultTimeout(15000);
  const errors = [];
  page.on("pageerror", (error) => errors.push(error.message));
  await page.goto(origin + "/admin/articles");
  const source = await page.evaluate(async () => {
    const request = async (path, method = "GET", body) => {
      const response = await fetch("/api/v1" + path, {
        method,
        headers: body ? { "Content-Type": "application/json" } : {},
        body: body ? JSON.stringify(body) : undefined,
      });
      if (!response.ok) throw Error("Native fixture request failed: " + response.status);
      return response.json();
    };
    const types = await request("/types");
    const post = types.items.find((type) => type.namespace === "core" && type.key === "post");
    if (!post) throw Error("Native post type missing");
    return request("/content", "POST", {
      type_id: post.type_id,
      locale: "en",
      title: "Native product picker article",
      slug: "native-product-picker",
      body: { format: "pressprout.blocks", version: 1, blocks: [] },
      values: [],
    });
  });
  const writes = [];
  page.on("request", (request) => {
    if (request.method() === "PUT" && new URL(request.url()).pathname === "/api/v1/content/" + source.content_id) {
      writes.push(request.postDataJSON());
    }
  });
  await page.goto(origin + "/admin/articles/" + source.content_id);
  await page.getByRole("button", { name: "Block editor", exact: true }).click();
  const tools = page.getByRole("toolbar", { name: "Document tools", exact: true });
  await tools.getByRole("button", { name: "Add block", exact: true }).click();
  const inserter = page.getByRole("dialog", { name: "Add block", exact: true });
  await inserter.getByRole("searchbox", { name: "Search blocks and patterns", exact: true }).fill("product");
  await inserter.getByRole("button", { name: /^Product reference/ }).click();
  const picker = page.getByRole("group", { name: "Product reference", exact: true });
  const browse = picker.getByRole("button", { name: "Browse approved products", exact: true });
  await browse.focus();
  await page.keyboard.press("Enter");
  const option = picker.getByRole("button", { name: new RegExp(product.id) });
  await option.waitFor();
  await option.focus();
  await page.keyboard.press("Space");
  assert.equal(writes.length, 0, "choosing a product saved the article implicitly");
  const before = await page.evaluate(
    async (id) => await (await fetch("/api/v1/content/" + id)).json(),
    source.content_id,
  );
  assert.equal(before.body.blocks.length, 0, "unsaved choice escaped the local draft");
  const save = page.getByRole("region", { name: "Publish", exact: true }).getByRole("button", {
    name: "Save draft",
    exact: true,
  });
  const saving = page.waitForResponse((response) =>
    response.url().endsWith("/api/v1/content/" + source.content_id) && response.request().method() === "PUT" &&
    response.status() === 200
  );
  await save.click();
  await saving;
  const saved = await page.evaluate(
    async (id) => await (await fetch("/api/v1/content/" + id)).json(),
    source.content_id,
  );
  assert.equal(writes.length, 1);
  assert.equal(saved.body.blocks.length, 1);
  assert.equal(saved.body.blocks[0].type, "commerce.product");
  assert.deepEqual(saved.body.blocks[0].attrs, { product_id: product.id });
  assert.equal(JSON.stringify(saved).includes("991337"), false);
  assert.equal(saved.published_revision ?? null, null);
  // Same-package disable/enable invalidates the frozen picker context; the stored
  // selection survives until an explicit context reload, without an implicit save.
  host("module", "disable", "--module", "commerce.catalog");
  host("module", "enable", "--module", "commerce.catalog");
  await browse.click();
  await picker.getByRole("alert").waitFor();
  assert.equal(await picker.locator("code").textContent(), product.id);
  assert.equal(writes.length, 1);
  await picker.getByRole("button", { name: "Reload product access", exact: true }).click();
  await browse.waitFor();
  await page.reload();
  await page.getByRole("group", { name: "Product reference", exact: true }).locator("code").filter({
    hasText: product.id,
  }).waitFor();
  host("module", "disable", "--module", "commerce.catalog");
  await page.reload();
  const fallback = page.getByRole("group", { name: "Product reference", exact: true });
  await fallback.locator("code").filter({ hasText: product.id }).waitFor();
  assert.equal(await fallback.getByRole("button", { name: "Browse approved products", exact: true }).count(), 0);
  const retained = await page.evaluate(
    async (id) => await (await fetch("/api/v1/content/" + id)).json(),
    source.content_id,
  );
  assert.deepEqual(retained.body.blocks[0].attrs, { product_id: product.id });
  host("module", "enable", "--module", "commerce.catalog");
  assert.deepEqual(errors, []);
  await page.close();
}
