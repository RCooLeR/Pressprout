import assert from "node:assert/strict";
import test from "node:test";
import {fileURLToPath} from "node:url";
import {build} from "esbuild";
import {deskSassPlugin} from "../styles.mjs";
import {chromium} from "playwright";

const root = fileURLToPath(new URL("../", import.meta.url));
const id = number => `00000000-0000-4000-8000-${String(number).padStart(12, "0")}`;

test("classic editor boxes collapse, reorder and hide, and the sidebar, image and SEO flows work", {timeout:120_000}, async () => {
  const {outputFiles} = await build({absWorkingDir:root, plugins:[deskSassPlugin()], entryPoints:["src/main.tsx", "styles/desk.scss"],
    bundle:true, platform:"browser", format:"esm", write:false, jsx:"automatic", outdir:"editor-test", external:["/admin/*"]});
  const javascript = outputFiles.find(file => file.path.endsWith("main.js")).text;
  const css = outputFiles.find(file => file.path.endsWith("desk.css")).text;
  const type = {type_id:id(1), key:"post", label:"Post"};
  const contentID = id(2), siblingID = id(3), imageID = id(4);
  const category = number => id(100 + number), tag = number => id(200 + number);
  let article = {content_id:contentID, type_id:type.type_id, type_key:"post", locale:"en", title:"How to read a seed packet",
    slug:"how-to-read-a-seed-packet", version:4, draft_revision:4, published_revision:4, generation:1, visibility:"public",
    path:"/en/how-to-read-a-seed-packet", schema_version:1, values:[], term_ids:[category(1)], featured_image_version_id:null,
    body:{format:"pressprout.blocks", version:1, blocks:[
      {id:id(301), type:"core.paragraph", version:1, attrs:{text:"A seed packet tells you when to sow and how deep."}},
      {id:id(302), type:"core.heading", version:1, attrs:{level:2, text:"Spacing"}},
      {id:id(303), type:"core.paragraph", version:1, attrs:{text:"Thin seedlings once they have two true leaves."}},
    ]}};
  const terms = {
    category:[{term_id:category(1), kind:"category", locale:"en", label:"Basics", slug:"basics"},
      {term_id:category(2), kind:"category", locale:"en", label:"Growing", slug:"growing"},
      {term_id:category(3), kind:"category", locale:"en", label:"Herbs", slug:"herbs", parent_id:category(2)}],
    tag:[{term_id:tag(1), kind:"tag", locale:"en", label:"sowing", slug:"sowing"}],
  };
  const media = {file_id:id(5), version_id:imageID, name:"seed-packet.jpg", bytes:48211, detected_type:"image/jpeg", editorial:true,
    featured_rendition:true, inline_rendition:true};
  const writes = [], termWrites = [], textReads = [], errors = [];
  // The account's editor preferences live on the server: a versioned document like the real API.
  let preferences = {version:0, preferences:{}};
  const origin = "http://editor.localhost";
  const browser = await chromium.launch({channel:process.env.PRESSPROUT_BROWSER_CHANNEL ?? "chrome"});
  try {
    const context = await browser.newContext({locale:"en-US", viewport:{width:1440, height:1000}});
    await context.route(origin + "/**", route => {
      const request = route.request(), url = new URL(request.url()), path = url.pathname, method = request.method();
      const reply = (json, status = 200) => route.fulfill({json, status});
      if (/^\/admin\/[^.]*$/.test(path)) return route.fulfill({contentType:"text/html", body:'<!doctype html><meta name="viewport" content="width=device-width,initial-scale=1"><style>' + css + '</style><body class="ps-admin"><div id="pressprout-admin"></div><script type="module" src="/bundle.js"></script>'});
      if (path === "/bundle.js") return route.fulfill({contentType:"text/javascript", body:javascript});
      if (path === "/api/v1/session") return reply({username:"marta", role:"admin", site_id:id(9), user_id:id(8), capabilities:["content","publish","seo","media","menus","taxonomy","discussion","forms","themes","analytics","downloads","users","settings"], 
         public_origin:"https://garden.example"});
      if (path === "/api/v1/session/preferences/editor") {
        if (method === "PUT") {
          if (request.headers()["if-match"] !== `"${preferences.version}"`) return reply({title:"stale"}, 412);
          preferences = {version:preferences.version + 1, preferences:request.postDataJSON()};
        }
        return reply(preferences);
      }
      if (path === "/api/v1/types") return reply({items:[type]});
      if (path === `/api/v1/types/${type.type_id}`) return reply({version:1, definition:{...type, namespace:"core", fields:[]}});
      if (path === "/api/v1/content") return reply({items:[article], total:1, page:1});
      if (path === `/api/v1/content/${contentID}`) {
        if (method === "PUT") {
          const changes = request.postDataJSON();
          writes.push(changes);
          article = {...article, ...changes, featured_image_version_id:changes.featured_image_version_id ?? article.featured_image_version_id,
            version:article.version + 1, draft_revision:article.draft_revision + 1};
        }
        return reply(article);
      }
      if (path === `/api/v1/content/${contentID}/translations`) return reply({items:[{content_id:siblingID, locale:"uk", title:"Як читати пакет насіння",
        version:1, draft_revision:1}]});
      if (path === `/api/v1/content/${contentID}/seo-focus`) return reply({version:1, phrases:["seed packet"]});
      if (path === "/api/v1/site/reading") return reply({default_locale:"en", locales:[{locale:"en"}, {locale:"uk"}, {locale:"pl"}]});
      if (path === "/api/v1/taxonomy/terms") {
        if (method === "POST") {
          const payload = request.postDataJSON();
          termWrites.push(payload);
          const created = {term_id:category(9), kind:payload.kind, locale:payload.locale, label:payload.label, slug:"tomatoes", parent_id:payload.parent_id};
          terms[payload.kind].push(created);
          return reply(created);
        }
        return reply({items:terms[url.searchParams.get("kind")] ?? []});
      }
      if (path === "/api/v1/media/selections" || path === "/api/v1/media/selections/summaries") return reply({items:[media]});
      if (path === `/api/v1/media/versions/${imageID}/texts`) {
        textReads.push(url.searchParams.get("locale"));
        return reply({version_id:imageID, locale:url.searchParams.get("locale"), alt:"Seed packet front", caption:"Spring sowing", revision:1});
      }
      if (path.endsWith("/preview") || path.endsWith("/schedule")) return reply({title:"Not found"}, 404);
      return reply({items:[], layouts:[]});
    });
    const page = await context.newPage();
    page.setDefaultTimeout(6000);
    page.on("pageerror", error => errors.push(error.message));
    const button = (name, within = page) => within.getByRole("button", {name, exact:true});
    const box = name => page.getByRole("region", {name, exact:true});
    await page.goto(`${origin}/admin/articles/${contentID}`);
    await page.getByRole("textbox", {name:"Title", exact:true}).waitFor();

    // Boxes collapse, move and hide through Screen options, and keep that after a reload.
    const sidebarOrder = () => page.locator(".ps-document-sidebar .rc-postbox-title").allTextContents();
    assert.deepEqual(await sidebarOrder(), ["Publish", "Categories", "Tags", "Featured image", "Document settings", "Language"]);
    await button("Toggle panel: Tags").click();
    assert.equal(await box("Tags").locator(".rc-postbox-body").isHidden(), true);
    await button("Move Featured image box up").click();
    assert.deepEqual((await sidebarOrder()).slice(0, 4), ["Publish", "Categories", "Featured image", "Tags"]);
    assert.equal(await box("Article tools").locator(".rc-postbox-body").isHidden(), true, "tools start collapsed");
    await button("Screen options").click();
    await page.getByRole("checkbox", {name:"Revisions", exact:true}).uncheck();
    assert.equal(await box("Revisions").count(), 0);
    // The layout is saved for this account and type shortly after the change.
    for (let attempt = 0; attempt < 50 && !preferences.preferences.boxes?.[type.type_id]?.hidden?.includes("revisions"); attempt++) await page.waitForTimeout(100);
    assert.deepEqual(preferences.preferences.boxes[type.type_id], {order:["categories", "featured", "tags", "document", "language"],
      collapsed:["tags"], hidden:["revisions"]});
    await page.reload();
    await page.getByRole("textbox", {name:"Title", exact:true}).waitFor();
    assert.deepEqual((await sidebarOrder()).slice(0, 4), ["Publish", "Categories", "Featured image", "Tags"]);
    assert.equal(await box("Tags").locator(".rc-postbox-body").isHidden(), true);
    assert.equal(await box("Revisions").count(), 0);
    await button("Toggle panel: Tags").click();

    // The edition selector: this edition, the translation and the site languages without one.
    const languages = page.getByRole("combobox", {name:"Article languages", exact:true});
    assert.equal((await languages.locator("option:checked").textContent()).trim(), "English — Editing · Published");
    await languages.locator("option", {hasText:/Ukrainian/}).waitFor({state:"attached"});
    await languages.locator('option[value="new:pl"]').waitFor({state:"attached"});

    // Categories: a tree, and a new category under a parent.
    const categories = box("Categories");
    const tree = await categories.locator(".ps-category-tree label").evaluateAll(labels => labels.map(label => [label.textContent, label.dataset.depth ?? "0"]));
    assert.deepEqual(tree, [["Basics", "0"], ["Growing", "0"], ["Herbs", "1"]]);
    await button("Add new category", categories).click();
    await categories.getByLabel("Label", {exact:true}).fill("Tomatoes");
    await categories.getByLabel("Parent category", {exact:true}).selectOption({label:"Growing"});
    await button("Create and select", categories).click();
    await categories.getByRole("checkbox", {name:"Tomatoes", exact:true}).waitFor();
    assert.equal(await categories.getByRole("checkbox", {name:"Tomatoes", exact:true}).isChecked(), true);
    assert.equal(termWrites[0].parent_id, category(2));
    assert.equal(await categories.locator('label[data-depth="1"]').filter({hasText:"Tomatoes"}).count(), 1);

    // Featured image through the media picker.
    const featured = page.getByRole("group", {name:"Featured image", exact:true});
    await button("Set featured image", featured).click();
    const featuredDialog = page.getByRole("dialog", {name:"Featured image", exact:true});
    await button("seed-packet.jpg", featuredDialog).click();
    await button("Set featured image", featuredDialog).click();
    await featuredDialog.waitFor({state:"detached"});
    await featured.getByText("seed-packet.jpg", {exact:true}).waitFor();
    await button("Remove featured image", featured).waitFor();

    // Images in the text come from the picker with the library's alt text and caption for the article's language.
    await button("Add media").click();
    const mediaDialog = page.getByRole("dialog", {name:"Add media", exact:true});
    await mediaDialog.getByLabel("Search media", {exact:true}).fill("seed");
    await button("Search", mediaDialog).click();
    await mediaDialog.getByLabel("Search media", {exact:true}).press("Enter");
    await button("seed-packet.jpg", mediaDialog).click();
    assert.equal(writes.length, 0, "searching the library inside the draft form saves nothing");
    await button("Insert into article", mediaDialog).click();
    await mediaDialog.waitFor({state:"detached"});
    // The image joins the classic editor's text (at the end: the caret was never placed) with its own copy of the texts.
    const inline = page.getByRole("group", {name:"Image: seed-packet.jpg", exact:true});
    await inline.getByText("Spring sowing", {exact:true}).waitFor();
    assert.equal(await page.getByRole("group", {name:"Editor", exact:true}).getByRole("button", {name:"Classic editor", exact:true}).getAttribute("aria-pressed"), "true");
    await box("Publish").waitFor();
    await button("Edit image details", inline).click();
    const details = page.getByRole("dialog", {name:"Image details", exact:true});
    assert.equal(await details.getByLabel("Alt text", {exact:true}).inputValue(), "Seed packet front");
    assert.equal(await details.getByLabel("Caption", {exact:true}).inputValue(), "Spring sowing");
    await button("Cancel", details).click();
    await details.waitFor({state:"detached"});
    assert.ok(textReads.length >= 1 && textReads.every(locale => locale === "en"), textReads.join());

    // SEO: the score and the checks follow the draft.
    const seo = box("SEO");
    await seo.locator(".ps-seo-score").filter({hasText:/^SEO score \d+ \/ 100$/}).waitFor();
    await seo.getByText("The focus phrase appears in the slug.", {exact:true}).waitFor();
    await seo.getByText("The focus phrase appears in an image’s alternative text.", {exact:true}).waitFor();
    await seo.getByRole("textbox", {name:"Search title", exact:true}).fill("Compost basics");
    await seo.getByText("Add the focus phrase to the search title.", {exact:true}).waitFor();
    await seo.getByText("14 / 60 characters", {exact:true}).waitFor();
    await seo.getByRole("textbox", {name:"Search title", exact:true}).fill("");

    // One ordinary save keeps the featured image, the new category and the inline image with its copied texts.
    const publish = box("Publish");
    await button("Save draft", publish).click();
    await page.getByText("Draft saved.", {exact:true}).waitFor();
    assert.equal(writes.length, 1);
    assert.equal(writes[0].featured_image_version_id, imageID);
    assert.deepEqual([...writes[0].term_ids].sort(), [category(1), category(9)].sort());
    assert.deepEqual(writes[0].body.blocks.at(-1).attrs, {version_id:imageID, alt:"Seed packet front", caption:"Spring sowing"});
    await publish.getByText("Unpublished changes", {exact:true}).waitFor();
    assert.equal(await publish.getByRole("button", {name:"Publish", exact:true}).evaluate(element => element.form.id), "article-publication-form");

    // Browse opens the Revisions box and its history once the box is shown again.
    await button("Screen options").click();
    await page.getByRole("checkbox", {name:"Revisions", exact:true}).check();
    await button("Browse", publish).click();
    assert.equal(await box("Revisions").locator("details").first().evaluate(details => details.open), true);

    // Choosing a missing language starts a translation in that language.
    await languages.selectOption("new:pl");
    await page.getByRole("heading", {name:"New translation", exact:true}).waitFor();
    assert.equal(await page.getByLabel("Locale", {exact:true}).inputValue(), "pl");

    await page.setViewportSize({width:390, height:844});
    assert.equal(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth + 1), true);
    assert.deepEqual(errors, []);
  } finally {await browser.close();}
});
