import assert from "node:assert/strict";
import test from "node:test";
import {fileURLToPath} from "node:url";
import {build} from "esbuild";
import {chromium} from "playwright";
import {openMenuEntry} from "./desk-menu.mjs";

test("field edit roles preserve protected nested values while allowing edits to sibling fields", {timeout:60_000}, async () => {
  const {outputFiles} = await build({entryPoints:[fileURLToPath(new URL("../src/main.tsx", import.meta.url))],
    bundle:true, platform:"browser", format:"esm", write:false, jsx:"automatic"});
  const origin = "http://desk.localhost";
  const id = number => `20000000-0000-4000-8000-${String(number).padStart(12, "0")}`;
  const type = {type_id:id(1), key:"article", label:"Article"};
  const fields = [
    {id:id(10), key:"panels", label:"Panels", kind:"container", layout:"panel"},
    {id:id(11), key:"caption", label:"Caption", kind:"text", parent_id:id(10)},
    {id:id(12), key:"notes", label:"Editor notes", kind:"text", parent_id:id(10),
      edit_roles:["editor", "custom:copy-editor"], editor_default:"Default notes"},
    {id:id(13), key:"hidden", label:"Hidden notes", kind:"text", parent_id:id(10),
      edit_roles:["editor"], hide_when_restricted:true},
    {id:id(14), key:"protected_parent", label:"Protected panel", kind:"container", layout:"panel", edit_roles:["editor"]},
    {id:id(15), key:"nested", label:"Restricted by parent", kind:"text", parent_id:id(14), edit_roles:["translator"]},
  ];
  const row = (field, number, ordinal = 0) => ({field_id:id(field), value_id:id(number), row_id:id(number + 20),
    kind:"container", state:"container", layout:"panel", ordinal});
  const value = (field, number, parent, text) => ({field_id:id(field), value_id:id(number), parent_value_id:id(parent),
    kind:"text", state:"scalar", ordinal:field - 11, text_value:text});
  const hidden = value(13, 23, 20, "Hidden text");
  const readOnly = value(12, 22, 20, "Read-only notes");
  const article = {
    content_id:id(2), type_id:type.type_id, version:1, draft_revision:1, schema_version:1,
    title:"Field permissions", slug:"field-permissions", locale:"uk", visibility:"public",
    body:{format:"pressprout.blocks", version:1, blocks:[]},
    values:[row(10,20), value(11,21,20,"Original caption"), readOnly, hidden, row(10,24,1),
      row(14,25,2), value(15,26,25,"Visible through the protected parent")],
  };
  const schemaPath = "/api/v1/types/" + type.type_id;
  const contentPath = "/api/v1/content/" + article.content_id;
  const schemaWrites = [], draftWrites = [];
  const browser = await chromium.launch({channel:process.env.PRESSPROUT_BROWSER_CHANNEL ?? "chrome"});
  try {
    const open = async (role, locale = "en-US") => {
      const context = await browser.newContext({locale});
      await context.route(origin + "/**", async route => {
        const request = route.request();
        const {pathname:path} = new URL(request.url());
        const method = request.method();
        const admin = role === "admin";
        const definition = {...type, fields:admin ? fields : fields.filter(field => field.id !== id(13))};
        const projected = () => ({...article, values:admin ? article.values : article.values.filter(item => item.field_id !== id(13))});
        if (/^\/admin\/[^.]*$/.test(path)) return route.fulfill({contentType:"text/html",
          body:'<!doctype html><div id="pressprout-admin"></div><script type="module" src="/bundle.js"></script>'});
        if (path === "/bundle.js") return route.fulfill({contentType:"application/javascript", body:outputFiles[0].text});
        if (path === "/api/v1/session") return route.fulfill({json:{username:role, role, capabilities:["content",...(admin ? ["seo","media","menus","taxonomy","discussion","forms","themes","analytics","downloads","users","settings"] : [])], 
          public_origin:"https://public.example"}});
        if (path === "/api/v1/types") return route.fulfill({json:{items:[type]}});
        if (path === schemaPath) {
          if (method === "PUT") {
            const updated = request.postDataJSON();
            schemaWrites.push(updated);
            return route.fulfill({json:{version:2, definition:updated}});
          }
          return route.fulfill({json:{version:1, definition,
            field_access:admin ? undefined : {restricted_structure:[id(10)], hidden:true}}});
        }
        if (path === "/api/v1/content") return route.fulfill({json:{items:[projected()]}});
        if (path === contentPath) {
          if (method === "PUT") {
            const change = request.postDataJSON();
            draftWrites.push(change.values);
            Object.assign(article, change, {values:[...change.values, hidden], version:2, draft_revision:2});
          }
          return route.fulfill({json:projected()});
        }
        if (path.endsWith("/schedule")) return route.fulfill({status:404});
        return route.fulfill({json:{items:[], layouts:[]}});
      });
      const page = await context.newPage();
      page.setDefaultTimeout(5_000);
      await page.goto(origin + "/admin/");
      return page;
    };
    const field = (page, name) => page.getByLabel(name, {exact:true});
    const button = (page, name) => page.getByRole("button", {name, exact:true});
    const openArticle = page => page.locator(".ps-article-library").getByText(article.title, {exact:true}).click();

    const operator = await open("admin");
    await openMenuEntry(operator, "Field groups");
    await operator.getByRole("table", {name:"Field groups list", exact:true}).getByRole("link", {name:type.label, exact:true}).click();
    const notes = operator.getByRole("group", {name:"Editor notes", exact:true});
    await button(operator, "Expand all fields").click();
    await notes.getByRole("tab", {name:"Permissions", exact:true}).click();
    const roleList = field(notes, "Field edit roles");
    assert.equal(await roleList.inputValue(), "editor, custom:copy-editor");
    await roleList.fill("editor, translator, custom:copy-editor");
    await field(notes, "Hide from roles that cannot edit").check();
    await button(operator, "Save schema").click();
    await operator.getByText("Schema updated.", {exact:true}).waitFor();
    const updated = schemaWrites[0].fields.find(item => item.id === id(12));
    assert.deepEqual(updated.edit_roles, ["editor", "translator", "custom:copy-editor"]);
    assert.equal(updated.hide_when_restricted, true);

    const translator = await open("translator", "uk-UA");
    await openArticle(translator);
    const panel = translator.getByRole("group", {name:"Panels · Рядок 1", exact:true});
    assert.equal(await field(panel, "Editor notes").inputValue(), "Read-only notes");
    assert.equal(await field(panel, "Editor notes").isDisabled(), true);
    assert.equal(await field(translator, "Restricted by parent").isDisabled(), true);
    assert.equal(await button(panel, "Видалити рядок").isDisabled(), true);
    assert.equal(await button(panel, "Перемістити рядок вниз").isEnabled(), true);
    assert.equal(await field(translator, "Hidden notes").count(), 0);
    assert.equal(await field(translator, "Значення користувацьких полів у JSON").count(), 0);
    await button(translator, "Додати рядок до поля «Panels»").click();
    const newRow = translator.getByRole("group", {name:"Panels · Рядок 3", exact:true});
    await newRow.waitFor();
    assert.equal(await field(newRow, "Editor notes").count(), 0);
    assert.equal(await button(newRow, "Додати значення до поля «Editor notes»").count(), 0);
    await field(panel, "Caption").fill("Translated caption");
    await button(translator, "Зберегти чернетку").click();
    await translator.getByText("Чернетку збережено.", {exact:true}).waitFor();
    assert.deepEqual(draftWrites[0].filter(item => item.field_id === id(12)), [readOnly]);
    assert.equal(draftWrites[0].some(item => item.field_id === id(13)), false);
    assert.equal(draftWrites[0].find(item => item.value_id === id(21)).text_value, "Translated caption");

    const copyEditor = await open("custom:copy-editor");
    await openArticle(copyEditor);
    assert.equal(await field(copyEditor, "Editor notes").isEnabled(), true);
  } finally { await browser.close(); }
});
