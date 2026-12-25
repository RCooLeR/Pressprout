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
  const media = {file_id:id(5), version_id:imageID, name:"seed-packet.svg", bytes:48211, detected_type:"image/svg+xml", editorial:true,
    featured_rendition:true, inline_rendition:true};
  const writes = [], termWrites = [], textReads = [], errors = [];
  // The account's editor preferences live on the server: a versioned document like the real API.
  let preferences = {version:0, preferences:{}};
  let saveFailure = 0, publishFailure = 0, publicationAttempts = 0;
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
         public_origin:"https://garden.example", site_languages:{default:"en", locales:["en","uk","pl"]}});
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
          if (saveFailure) return reply({title:"Session expired"}, saveFailure);
          if (request.headers()["if-match"] !== `"${article.version}"`) return reply({title:"stale"}, 412);
          const changes = request.postDataJSON();
          writes.push(changes);
          article = {...article, ...changes, featured_image_version_id:changes.featured_image_version_id ?? article.featured_image_version_id,
            version:article.version + 1, draft_revision:article.draft_revision + 1};
        }
        return reply(article);
      }
      if (path === `/api/v1/content/${contentID}/publication` && method === "POST") {
        if (request.headers()["if-match"] !== `"${article.version}"`) return reply({title:"stale"}, 412);
        publicationAttempts++;
        if (publishFailure) return reply({title:"Review required"}, publishFailure);
        const {revision, path, visibility} = request.postDataJSON();
        article = {...article, published_revision:revision, path, visibility, version:article.version + 1, generation:article.generation + 1};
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
    await button("seed-packet.svg", featuredDialog).click();
    await button("Set featured image", featuredDialog).click();
    await featuredDialog.waitFor({state:"detached"});
    await featured.getByText("seed-packet.svg", {exact:true}).waitFor();
    await button("Remove featured image", featured).waitFor();

    // Images in the text come from the picker with the library's alt text and caption for the article's language.
    await button("Add media").click();
    const mediaDialog = page.getByRole("dialog", {name:"Add media", exact:true});
    await mediaDialog.getByLabel("Search media", {exact:true}).fill("seed");
    await button("Search", mediaDialog).click();
    await mediaDialog.getByLabel("Search media", {exact:true}).press("Enter");
    await button("seed-packet.svg", mediaDialog).click();
    assert.equal(writes.length, 0, "searching the library inside the draft form saves nothing");
    await button("Insert into article", mediaDialog).click();
    await mediaDialog.waitFor({state:"detached"});
    // The image joins the classic editor's text (at the end: the caret was never placed) with its own copy of the texts.
    const inline = page.getByRole("group", {name:"Image: seed-packet.svg", exact:true});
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
    const release = button("Publish draft revision 5", publish);
    assert.equal(await release.evaluate(element => element.form.id), "article-publication-form");
    const visibility = publish.getByRole("combobox", {name:"Visibility", exact:true});
    const address = publish.locator(".ps-publish-path input");
    await address.fill("/en/next");
    for (const choice of ["private", "public"]) {
      await visibility.selectOption(choice);
      await button(`Make revision 4 ${choice}`, publish).click();
      await publish.locator(".ps-publish-status").getByText(choice === "private" ? "Private" : "Published", {exact:true}).waitFor();
      assert.equal(article.visibility, choice);
      assert.equal(article.path, "/en/how-to-read-a-seed-packet");
      assert.equal(article.published_revision, 4);
      assert.equal(article.draft_revision, 5);
      assert.equal(await address.inputValue(), "/en/next");
    }
    await release.click();
    await button("Update", publish).waitFor();
    assert.equal(article.published_revision, 5);
    assert.equal(article.path, "/en/next");

    // Local sign-in keeps edits mounted. Never replay a write after signing in.
    const title = page.getByRole("textbox", {name:"Title", exact:true});
    const combined = button("Save draft → Publish", publish);
    const attempts = publicationAttempts;
    await title.fill("Seed packet update");
    await address.fill("/en/custom");
    saveFailure = 401;
    await combined.click();
    await page.getByLabel("Password", {exact:true}).fill("fixture password");
    saveFailure = 0;
    await page.getByRole("button", {name:"Sign in", exact:true}).click();
    await combined.waitFor();
    assert.equal(await title.inputValue(), "Seed packet update");
    assert.equal(publicationAttempts, attempts);
    assert.equal(article.draft_revision, 5);

    // A refused second step preserves the saved revision and custom path.
    publishFailure = 403;
    await combined.click();
    await page.getByText(/Draft saved.*Review required/).first().waitFor();
    assert.equal(article.draft_revision, 6);
    assert.equal(article.published_revision, 5);
    assert.equal(await address.inputValue(), "/en/custom");
    publishFailure = 0;
    await button("Publish draft revision 6", publish).click();
    await button("Update", publish).waitFor();
    assert.equal(article.published_revision, 6);
    assert.equal(article.path, "/en/custom");
    await title.fill("Final seed guide");
    await combined.click();
    await button("Update", publish).waitFor();
    assert.equal(article.published_revision, 7);
    assert.equal(publicationAttempts, attempts + 3);

    // Browse opens the Revisions box and its history once the box is shown again.
    await button("Screen options").click();
    await page.getByRole("checkbox", {name:"Revisions", exact:true}).check();
    await button("Browse", publish).click();
    await box("Revisions").getByRole("combobox", {name:"Compare against", exact:true}).waitFor();

    // Choosing a missing language starts a translation in that language.
    await languages.selectOption("new:pl");
    await page.getByRole("heading", {name:"New translation", exact:true}).waitFor();
    assert.equal(await box("Language").locator("select[form=article-draft-form]").inputValue(), "pl");

    await page.setViewportSize({width:390, height:844});
    assert.equal(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth + 1), true);
    await page.setViewportSize({width:1440, height:1000});
    const classic = page.locator(".ps-classic-body");
    const editor = classic.locator("[contenteditable=true]");
    const saveAndReload = async () => {
      await button("Save draft", publish).click();
      await page.getByText("Draft saved.", {exact:true}).waitFor();
      await page.reload();
      await editor.waitFor();
    };
    for (const visual of [true,false]) {
      article.body = {format:"pressprout.blocks", version:1, design:{[id(301)]:{anchor:"first"}},
        blocks:[301,302].map(number=>({id:id(number), type:"core.paragraph", version:1, attrs:{text:"Same"}}))};
      await page.goto(origin + "/admin/articles/" + contentID);
      await editor.waitFor();
      if (visual) {
        await editor.press("Control+Home");
        await page.keyboard.press("Shift+End");
        await button("Link", classic).click();
        await classic.locator(".rich-editor-link").waitFor();
        await editor.press("Control+Home");
        await page.keyboard.type("New ");
        assert.equal(await classic.locator(".rich-editor-link").count(), 0);
        await button("Link", classic).click();
        await button("Code", classic.locator(".ps-classic-tabs")).click();
        await button("Visual", classic.locator(".ps-classic-tabs")).click();
        await button("Undo", classic).click();
        assert.equal(await editor.locator("p").first().textContent(), "Same");
        assert.equal(await classic.locator(".rich-editor-link").count(), 0);
        await button("Redo", classic).click();
      } else {
        await button("Code", classic.locator(".ps-classic-tabs")).click();
        await classic.getByLabel("Body HTML").fill("<p>New Same</p><p>Same</p>");
      }
      await saveAndReload();
      assert.deepEqual(article.body.blocks.map(block=>[block.id,block.attrs.text]), [[id(301),"New Same"],[id(302),"Same"]]);
      assert.equal(article.body.design[id(301)].anchor,"first");
      assert.deepEqual(await editor.locator("p").allTextContents(), ["New Same","Same"]);
    }
    article.body = {format:"pressprout.blocks", version:1, design:{[id(301)]:{anchor:"pricing"}},
      blocks:[{id:id(301), type:"core.heading",version:1,attrs:{level:2,text:"Prices"}}]};
    await page.reload();
    await button("Code", classic.locator(".ps-classic-tabs")).click();
    await classic.getByLabel("Body HTML").fill("<p>Introduction</p><h2>New prices</h2>");
    await saveAndReload();
    assert.equal(article.body.blocks[1].id,id(301));
    assert.notEqual(article.body.blocks[0].id,id(301));
    assert.equal(article.body.design[id(301)].anchor,"pricing");
    const paste = async html => {
      await editor.press("Control+a");
      await editor.evaluate((element,html)=>{
        const clipboardData = new DataTransfer();
        clipboardData.setData("text/html", html);
        element.dispatchEvent(new ClipboardEvent("paste",{clipboardData,bubbles:true,cancelable:true}));
      },html);
    };
    await paste('<p><a href="mailto:a@example.org">Email</a> <a href="tel:+12345">Call</a></p>');
    await classic.getByText(/Some pasted links were removed/).waitFor();
    assert.equal(await editor.locator("a").count(),0);
    assert.equal(await editor.innerText(),"Email Call");
    await button("Undo",classic).click();
    for (const [html,selector,count] of [
      ["<ul>"+"<li>a</li>".repeat(13)+"</ul><ol>"+"<li>b</li>".repeat(12)+"</ol>","li",25],
      ["<p>Text</p>".repeat(301),"p",301],
    ]) {
      const before = await editor.innerText();
      await paste(html);
      assert.equal(await editor.locator(selector).count(),count);
      await button("Undo",classic).click();
      assert.equal(await editor.innerText(),before);
      await button("Redo",classic).click();
      await saveAndReload();
      assert.equal(await editor.locator(selector).count(),count);
    }
    await paste("<p>Text</p>".repeat(1001));
    await classic.getByText(/would exceed 1,000 blocks/).waitFor();
    assert.equal(await editor.locator("p").count(),301);
    await button("Code", classic.locator(".ps-classic-tabs")).click();
    await classic.getByLabel("Body HTML").fill("<ul>"+"<li>x</li>".repeat(1001)+"</ul>");
    await classic.getByRole("alert").filter({hasText:/would exceed 1,000 list items/}).waitFor();
    await button("Revert code changes",classic).click();
    assert.deepEqual(errors, []);
  } finally {await browser.close();}
});
