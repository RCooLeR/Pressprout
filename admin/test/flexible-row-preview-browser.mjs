import assert from "node:assert/strict";
import test from "node:test";
import {fileURLToPath} from "node:url";
import {build} from "esbuild";
import {chromium} from "playwright";

test("the desk previews a saved public flexible row and revokes its session link", {timeout:60_000}, async () => {
  const {outputFiles} = await build({entryPoints:[fileURLToPath(new URL("../src/main.tsx", import.meta.url))],
    bundle:true, platform:"browser", format:"esm", write:false, jsx:"automatic"});
  const origin = "http://desk.localhost";
  const id = number => `10000000-0000-4000-8000-${String(number).padStart(12, "0")}`;
  const container = (number, label, extra) => ({id:id(number), key:`field_${number}`, label, kind:"container", public:true, ...extra});
  const fields = [
    container(10, "Content panels", {one_layout:true}),
    container(11, "Banner", {parent_id:id(10), layout:"banner"}),
    container(12, "Private panel", {parent_id:id(10), layout:"private", public:false}),
    {id:id(13), key:"caption", label:"Caption", kind:"text", public:true, parent_id:id(11)},
    {id:id(17), key:"priority", label:"Priority", kind:"integer", public:true, parent_id:id(11)},
    container(14, "Private wrapper", {public:false}),
    container(15, "Nested panels", {one_layout:true, parent_id:id(14)}),
    container(16, "Nested banner", {parent_id:id(15), layout:"nested"}),
  ];
  const row = (field, value, rowID, parent, layout, ordinal = 0) => ({field_id:id(field), kind:"container", state:"container",
    value_id:id(value), row_id:id(rowID), parent_value_id:parent ? id(parent) : undefined, layout, ordinal});
  const type = {type_id:id(1), key:"article", label:"Article"};
  const opaque = {id:id(51),type:"core.field-row",version:1,attrs:{field_id:id(10),row_id:id(30),private:"Opaque metadata"}};
  const article = {content_id:id(2), type_id:type.type_id, version:4, draft_revision:3, schema_version:1,
    title:"Panels in a draft", slug:"panels", locale:"en", visibility:"public",
    body:{format:"pressprout.blocks", version:1, blocks:[opaque], excerpt:"Retain this excerpt."}, values:[
      row(10, 20, 30), row(11, 21, 31, 20, "banner"),
      {field_id:id(13), value_id:id(22), parent_value_id:id(21), kind:"text", state:"scalar", text_value:"Original caption"},
      {field_id:id(17), value_id:id(28), parent_value_id:id(21), kind:"integer", state:"scalar", integer_value:1},
      row(10, 23, 33, undefined, undefined, 1), row(12, 24, 34, 23, "private"),
      row(14, 25, 35), row(15, 26, 36, 25), row(16, 27, 37, 26, "nested"),
    ]};
  const endpoint = `/api/v1/content/${article.content_id}`;
  const previews = endpoint + "/previews";
  const release = {id:"pressprout.archive", version:"1.0.0", digest:"a".repeat(64)};
  const issued = [];
  const revoked = [];
  const url = "https://public.example/admin-preview/row";
  const browser = await chromium.launch({channel:process.env.PRESSPROUT_BROWSER_CHANNEL ?? "chrome"});
  try {
    const open = async (role, locale, canPreview = true) => {
      const context = await browser.newContext({locale});
      await context.route(origin + "/**", async route => {
        const request = route.request();
        const {pathname:path} = new URL(request.url());
        if (/^\/admin\/[^.]*$/.test(path)) return route.fulfill({contentType:"text/html",
          body:'<!doctype html><div id="pressprout-admin"></div><script type="module" src="/bundle.js"></script>'});
        if (path === "/bundle.js") return route.fulfill({contentType:"application/javascript", body:outputFiles[0].text});
        if (path === "/api/v1/session") return route.fulfill({json:{username:role, role, capabilities:[...(role === "editor" ? ["content"] : []),...(role === "publisher" ? ["publish"] : [])],
           can_preview:canPreview, can_list_theme_releases:role === "editor", public_origin:"https://public.example"}});
        if (path === "/api/v1/types") return route.fulfill({json:{items:[type]}});
        if (path === "/api/v1/types/" + type.type_id) return route.fulfill({json:{version:1, definition:{...type, fields}}});
        if (path === "/api/v1/themes/releases") return route.fulfill({json:{items:[release]}});
        if (path === "/api/v1/content") return route.fulfill({json:{items:[article]}});
        if (path === endpoint) {
          if (request.method() === "PUT") Object.assign(article, request.postDataJSON(), {version:5, draft_revision:4});
          return route.fulfill({json:article});
        }
        if (path === endpoint + "/schedule") return route.fulfill({status:404});
        if (path === previews && request.method() === "GET") {
          const items = issued.map((item, index) => ({...item, id:id(40 + index), theme_id:item.theme?.id,
            theme_version:item.theme?.version, expires_at:new Date(Date.now() + 600_000).toISOString()}))
            .filter(item => !revoked.includes(previews + "/" + item.id));
          return route.fulfill({json:{items}});
        }
        if (path === previews && request.method() === "POST") {
          issued.push(request.postDataJSON());
          const key = id(39 + issued.length);
          return route.fulfill({status:201, json:{id:key, url:request.postDataJSON().flexible_row_id ? url : url + "/" + key,
            expires_at:new Date(await route.request().frame().evaluate(() => Date.now() + 60_000)).toISOString()}});
        }
        if (path.startsWith(previews + "/") && request.method() === "DELETE") {
          revoked.push(path);
          return route.fulfill({status:204});
        }
        return route.fulfill({json:{items:[], layouts:[]}});
      });
      const page = await context.newPage();
      page.setDefaultTimeout(5_000);
      await page.goto(origin + "/admin/");
      await page.locator(".ps-article-library").getByText(article.title, {exact:true}).click();
      return page;
    };
    const editor = await open("editor", "en-US");
    const panel = editor.getByRole("group", {name:"Content panels · Row 1", exact:true});
    await panel.getByText("Preview this row", {exact:true}).click();
    assert.equal(await editor.getByText("Preview this row", {exact:true}).count(), 1);
    const issue = panel.getByRole("button", {name:"Create row preview link", exact:true});
    const priority = panel.getByLabel("Priority", {exact:true});
    await priority.fill("-");
    await issue.click();
    assert.equal(await priority.evaluate(input => input.validity.customError && document.activeElement === input), true);
    assert.equal(issued.length, 0);
    await priority.fill("1");
    await panel.getByLabel("Caption", {exact:true}).fill("Updated caption");
    assert.equal(await issue.isDisabled(), true);
    await panel.getByText("Save the draft to preview this row.", {exact:true}).waitFor();
    assert.equal(issued.length, 0);
    await editor.getByRole("button", {name:"Save draft", exact:true}).click();
    await panel.getByRole("checkbox", {name:"Preview an installed theme", exact:true}).check();
    await panel.getByRole("button", {name:`Choose ${release.id} ${release.version}`, exact:true}).click();
    await issue.click();
    const link = panel.getByRole("link", {name:"Open row preview ↗", exact:true});
    await link.waitFor();
    assert.equal(await link.getAttribute("href"), url);
    assert.equal(await link.getAttribute("rel"), "noreferrer");
    assert.deepEqual(issued, [{revision:4, theme:{id:release.id, version:release.version}, flexible_row_id:id(30)}]);
    await panel.getByRole("button", {name:"Revoke row preview link", exact:true}).click();
    await link.waitFor({state:"detached"});
    assert.deepEqual(revoked, [previews + "/" + id(40)]);
    // New modules come from the layout picker.
    await editor.getByRole("button", {name:"Add Content panels module", exact:true}).click();
    await editor.getByRole("group", {name:"Layouts of Content panels", exact:true}).getByRole("button", {name:/^Banner/}).click();
    const newRow = editor.getByRole("group", {name:"Content panels · Row 3", exact:true});
    await newRow.getByText("Preview this row", {exact:true}).click();
    assert.equal(await newRow.getByRole("button", {name:"Create row preview link", exact:true}).isDisabled(), true);

    const insert = editor.getByRole("combobox",{name:"Flexible row to insert",exact:true});
    const options = insert.getByRole("option");
    assert.deepEqual(await options.allTextContents(),["Choose a flexible row","Content panels · Row 1 · Banner","Content panels · Row 3 · Banner"]);
    await insert.selectOption({label:"Content panels · Row 1 · Banner"});
    await editor.getByRole("button",{name:"Add flexible row block",exact:true}).click();
    await editor.getByRole("button",{name:"Go to referenced row",exact:true}).click();
    assert.equal(await panel.evaluate(element=>element===document.activeElement),true);
    const target = editor.getByRole("combobox",{name:"Flexible row",exact:true});
    await target.selectOption({label:"Content panels · Row 3 · Banner"});
    await editor.getByRole("button",{name:"Move block 2 up",exact:true}).click();
    const savePlacement = editor.waitForResponse(response=>response.url().endsWith(endpoint) && response.request().method()==="PUT");
    await editor.getByRole("button",{name:"Save draft",exact:true}).click();
    await savePlacement;
    assert.deepEqual(article.body.blocks[1],opaque);
    assert.equal(article.body.excerpt,"Retain this excerpt.");
    const placed = article.body.blocks[0];
    const newRowID = article.values.find(value=>value.field_id===id(10) && ![id(30),id(33)].includes(value.row_id)).row_id;
    assert.deepEqual(placed,{id:placed.id,type:"core.field-row",version:1,attrs:{field_id:id(10),row_id:newRowID}});
    assert.deepEqual(article.body.field_row_blocks,[placed.id]);
    await editor.getByRole("button",{name:"Remove Content panels · Row 3",exact:true}).click();
    await editor.getByText("The referenced row is unavailable. Choose another row or remove this block.",{exact:true}).waitFor();
    const rowBlock = editor.locator(".ps-block").filter({has:target});
    await rowBlock.focus();
    await rowBlock.getByRole("button",{name:"Options",exact:true}).click();
    await editor.getByRole("menuitem",{name:"Remove block",exact:true}).click();
    const saveRemoval = editor.waitForResponse(response=>response.url().endsWith(endpoint) && response.request().method()==="PUT");
    await editor.getByRole("button",{name:"Save draft",exact:true}).click();
    await saveRemoval;
    assert.equal(article.body.field_row_blocks,undefined);
    assert.deepEqual(article.body.blocks,[opaque]);

    const publisher = await open("publisher", "uk-UA");
    const publisherPanel = publisher.getByRole("group", {name:"Content panels · Рядок 1", exact:true});
    await publisherPanel.getByText("Попередній перегляд рядка", {exact:true}).click();
    assert.equal(await publisherPanel.getByLabel("Caption", {exact:true}).isDisabled(), true);
    await publisherPanel.getByRole("button", {name:"Створити посилання для перегляду рядка", exact:true}).click();
    await publisherPanel.getByRole("link", {name:"Відкрити перегляд рядка ↗", exact:true}).waitFor();
    assert.deepEqual(issued[1], {revision:4, flexible_row_id:id(30)});

    await editor.clock.install();
    await issue.click();
    await link.waitFor();
    const create = editor.getByRole("button", {name:"Create preview link", exact:true});
    const revoke = editor.getByRole("button", {name:"Revoke preview link", exact:true});
    const articleLink = editor.getByRole("link", {name:"Open preview ↗", exact:true});
    await create.click();
    await articleLink.waitFor();
    const first = id(39 + issued.length);
    await editor.locator(".ps-publish-options > summary").click();
    await editor.locator(".ps-publish-options").getByRole("checkbox").check();
    await editor.locator(".ps-publish-options").getByRole("button", {name:`Choose ${release.id} ${release.version}`}).click();
    await create.click();
    await articleLink.waitFor();
    const second = id(39 + issued.length);
    assert.equal(await revoke.count(), 2);
    await revoke.first().click();
    await revoke.nth(1).waitFor({state:"detached"});
    assert.deepEqual(revoked, [previews + "/" + id(40), previews + "/" + first]);
    assert.equal(await articleLink.getAttribute("href"), url + "/" + second);
    await editor.clock.fastForward(90_000);
    await issue.waitFor();
    assert.equal(await articleLink.count(), 0);
    assert.equal(await revoke.count(), 0);
    await issue.click();
    await link.waitFor();

    await create.click();
    await articleLink.waitFor();
    const last = id(39 + issued.length);
    await editor.reload();
    if (await editor.locator(".ps-article-library").isVisible()) await editor.locator(".ps-article-library").getByText(article.title, {exact:true}).click();
    await editor.getByText("Preview options", {exact:true}).click();
    await editor.getByText("Manage preview links", {exact:true}).click();
    const listed = key => editor.getByText(key, {exact:true}).locator("..").locator("..");
    await listed(last).getByRole("button").click();
    await listed(last).waitFor({state:"detached"});
    await listed(second).waitFor();
    assert.equal(revoked.at(-1), previews + "/" + last);
    assert.equal(await articleLink.count(), 0);

    const viewer = await open("editor", "en-US", false);
    await viewer.getByRole("group", {name:"Content panels · Row 1", exact:true}).waitFor();
    assert.equal(await viewer.getByRole("button", {name:"Create preview link", exact:true}).count(), 0);
    assert.equal(await viewer.getByText("Preview options", {exact:true}).count(), 0);
    assert.equal(await viewer.getByText("Preview this row", {exact:true}).count(), 0);
  } finally { await browser.close(); }
});
