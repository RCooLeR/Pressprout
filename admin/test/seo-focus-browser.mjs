import assert from "node:assert/strict";
import test from "node:test";
import {fileURLToPath} from "node:url";
import {build} from "esbuild";
import {chromium} from "playwright";

test("a saved article analyzes primary and related focus groups separately and reconciles them across languages", {timeout:60_000}, async () => {
  const {outputFiles} = await build({entryPoints:[fileURLToPath(new URL("../src/main.tsx", import.meta.url))],
    bundle:true, platform:"browser", format:"esm", write:false, jsx:"automatic"});
  const origin = "http://desk.localhost";
  const id = number => `00000000-0000-4000-8000-${String(number).padStart(12, "0")}`;
  const type = {type_id:id(9), key:"article", label:"Article"};
  let article = {content_id:id(1), type_id:type.type_id, version:8, draft_revision:2, title:"Публікація редакції",
    locale:"uk", slug:"sample", values:[], schema_version:1,
    body:{format:"pressprout.blocks", version:1, blocks:[{id:id(2), type:"core.paragraph", version:1,
      attrs:{text:"Мʼяка вода. Садова вода. Дощова вода."}}]}};
  let focus = {version:1, phrases:["м’яка вода"], related:[["садова вода", "дощова вода"]]};
  const articlePath = `/api/v1/content/${article.content_id}`;
  const focusPath = `${articlePath}/seo-focus`;
  const reads = [];
  const focusWrites = [];
  const draftWrites = [];
  const browser = await chromium.launch({channel:process.env.PRESSPROUT_BROWSER_CHANNEL ?? "chrome"});
  async function open(editable, locale="en-US") {
    const context = await browser.newContext({locale});
    await context.route(origin + "/**", async route => {
      const request = route.request();
      const path = new URL(request.url()).pathname;
      const method = request.method();
      const json = (payload, status=200) => route.fulfill({json:payload, status});
      if (/^\/admin\/[^.]*$/.test(path)) return route.fulfill({contentType:"text/html",
        body:'<!doctype html><div id="pressprout-admin"></div><script type="module" src="/bundle.js"></script>'});
      if (path === "/bundle.js") return route.fulfill({contentType:"application/javascript", body:outputFiles[0].text});
      if (path === "/api/v1/session") return json({username:"reviewer", role:"editor",
        seo_preview:editable ? {title_pattern:"{title}", title_separator:"|", site_titles:{uk:"Сад",en:"Garden"},
          types:{article:{title_pattern:"{title} {sep} {site}",description:"Article summary"}},social_title:"Shared title"} : undefined,
        site_id:id(3), user_id:id(editable ? 4 : 5), public_origin:"https://public.example", capabilities:editable ? ["content","seo"] : ["publish"]});
      if (path === "/api/v1/types") return json({items:[type]});
      if (path === `/api/v1/types/${type.type_id}`) return json({version:1, definition:{...type,fields:[]}});
      if (path === "/api/v1/content" && new URL(request.url()).searchParams.get("state") === "redirect-destinations") {
        return json({items:[{content_id:id(11),title:"Main guide",locale:"en",path:"/en/main"}]});
      }
      if (path === "/api/v1/content") return json({items:[article]});
      if (path === articlePath) {
        if (method === "GET") return json(editable ? article : {...article, body:{...article.body, seo:undefined}});
        const changes = request.postDataJSON();
        draftWrites.push({tag:request.headers()["if-match"], changes});
        article = {...article, ...changes, version:article.version+1, draft_revision:article.draft_revision+1};
        return json(article);
      }
      if (path === articlePath + "/schedule") return route.fulfill({status:204});
      if (path === focusPath) {
        if (method === "GET") {
          reads.push(editable);
          return json(focus);
        }
        assert.equal(editable, true);
        const tag = request.headers()["if-match"];
        const body = request.postDataJSON();
        focusWrites.push({tag, body});
        if (tag !== `"${focus.version}"`) return json({current:focus}, 412);
        focus = {version:focus.version+1, ...body};
        return json(focus);
      }
      return json({items:[], layouts:[]});
    });
    const page = await context.newPage();
    page.setDefaultTimeout(5000);
    await page.goto(origin + "/admin/");
    await page.locator(".ps-article-library").getByText(article.title, {exact:true}).click();
    return page;
  }
  try {
    const page = await open(true);
    const field = (name) => page.getByRole("textbox", {name, exact:true});
    const button = (name) => page.getByRole("button", {name, exact:true});
    const group = (name) => page.getByRole("group", {name, exact:true});
    const count = (groupName, label) => page.getByRole("region", {name:/Focus phrase matches|Збіги ключових фраз/})
      .locator(`dl[aria-label="${groupName}"] > div`).filter({has:page.getByText(label,{exact:true})}).locator("dd");
    await page.getByText("SEO focus phrases", {exact:true}).waitFor();
    await page.getByText("SEO readability", {exact:true}).click();
    const analysis = page.getByRole("region",{name:"SEO readability",exact:true});
    const paragraph = field("Article body");
    const original = await paragraph.innerText();
    const longSentence = "П’ять ранків проф. Іван і редакція " + "збирали насіння для нового саду ".repeat(22).trim() + ".";
    const lengthy = longSentence + " Пʼять ранків ішов дощ. П'ять ранків було хмарно.";
    const finding = (region, label) => region.locator("dl > div").filter({has:page.getByText(label,{exact:true})});
    const longParagraphs = "Long paragraphs (over 100 words)";
    const longSentences = "Long sentences or headings (over 25 words)";
    const repeated = "Repeated openings (3 or more consecutive sentences in one paragraph)";
    assert.equal(await finding(analysis,longSentences).locator("q").count(),0);
    await paragraph.fill(lengthy);
    await finding(analysis,longSentences).locator("q").waitFor();
    assert.equal(await finding(analysis,longSentences).locator("q").getAttribute("lang"),"uk");
    assert.equal(await finding(analysis,longParagraphs).locator("q").count(),1);
    assert.equal(await finding(analysis,repeated).locator("strong").textContent(),"п'ять ранків");
    assert.equal(await button("Save draft").isEnabled(),true);
    assert.equal(draftWrites.length,0);
    await page.getByRole("combobox",{name:"Interface language",exact:true}).selectOption("uk");
    const translatedAnalysis = page.getByRole("region",{name:"Читабельність тексту",exact:true});
    await translatedAnalysis.getByText("Довгі абзаци (понад 100 слів)",{exact:true}).waitFor();
    assert.equal(await translatedAnalysis.locator("strong").textContent(),"п'ять ранків");
    await page.getByRole("textbox",{name:"Текст матеріалу",exact:true}).fill(original);
    assert.equal(await translatedAnalysis.locator("q").count(),0);
    await page.getByRole("combobox",{name:"Мова інтерфейсу",exact:true}).selectOption("en");
    // The SEO checks count the primary phrase, so the editor reads the phrases with the article.
    assert.deepEqual(reads, [true]);
    await page.getByText("SEO focus phrases", {exact:true}).click();
    await field("Primary phrase").waitFor();
    assert.equal(await field("Primary phrase").inputValue(), "м’яка вода");
    assert.equal(await field("Related phrase 1").inputValue(), "садова вода");
    assert.equal(await group("Related phrase 1").getByRole("textbox", {name:"Variant 1"}).inputValue(), "дощова вода");
    assert.equal(await button("Save focus phrases").isDisabled(), true);
    await group("Primary phrase").getByRole("button", {name:"Add variant"}).click();
    await group("Primary phrase").getByRole("textbox", {name:"Variant 1"}).fill("м’якої води");
    await field("Title").fill("М'яка вода: М’яка вода. Дощова вода.");
    assert.equal(await count("Primary phrase", "Article title").innerText(), "2");
    assert.equal(await count("Primary phrase", "Search title (uses article title)").innerText(), "2");
    assert.equal(await count("Primary phrase", "Body text").innerText(), "1");
    assert.equal(await count("Related phrase 1", "Article title").innerText(), "1");
    assert.equal(await count("Related phrase 1", "Body text").innerText(), "2");
    await button("Add related phrase").click();
    assert.equal(await button("Save focus phrases").isDisabled(), true);
    await field("Related phrase 2").fill("М'яка вода");
    await page.getByText("Use a distinct focus phrase for each group.", {exact:true}).waitFor();
    await field("Related phrase 2").fill("питна вода");
    await group("Related phrase 2").getByRole("button", {name:"Add variant"}).click();
    await group("Related phrase 2").getByRole("textbox", {name:"Variant 1"}).fill("дощова вода");
    assert.equal(await button("Save focus phrases").isEnabled(), true);
    await page.getByText("No article override. The site default is outside this analysis.", {exact:true}).waitFor();
    await page.getByRole("navigation", {name:"Search and social metadata"}).getByRole("button", {name:"General"}).click();
    const preview = group("Search preview");
    assert.equal(await preview.locator("strong").innerText(), (await field("Title").inputValue()) + " | Сад");
    assert.equal(await preview.locator("p").innerText(), "Article summary");
    const tabs = page.getByRole("navigation", {name:"Search and social metadata"});
    await tabs.getByRole("button", {name:"Social"}).click();
    const social = group("Social preview");
    assert.equal(await social.locator("strong").innerText(), "Shared title");
    assert.equal(await social.locator("p").innerText(), "Article summary");
    await field("Social title").fill("My own title");
    assert.equal(await social.locator("strong").innerText(), "My own title");
    await field("Social title").fill("");
    await tabs.getByRole("button", {name:"Advanced"}).click();
    const chooser = page.locator(".ps-destination-search");
    await chooser.getByRole("button", {name:"Search", exact:true}).click();
    const pick = chooser.getByRole("button", {name:"Select Main guide (en)"});
    await pick.click();
    await button("Use this page").click();
    assert.equal(await button("Use this page").count(), 0);
    await pick.click();
    await tabs.getByRole("button", {name:"General"}).click();
    await field("Search title").fill("М’якої води");
    await field("Search description").fill("М’яка вода у статті");
    const snippet = group("Search preview");
    assert.equal(await snippet.locator("strong").innerText(), "М’якої води");
    assert.equal(await snippet.locator("p").innerText(), "М’яка вода у статті");
    assert.equal(await count("Primary phrase", "Search title override").innerText(), "1");
    assert.equal(await count("Primary phrase", "Search description override").innerText(), "1");
    assert.equal(await count("Related phrase 2", "Search title override").innerText(), "0");

    await page.getByRole("combobox", {name:"Interface language", exact:true}).selectOption("uk");
    assert.equal(await field("Основна фраза").getAttribute("lang"), "uk");
    const primaryVariant = group("Основна фраза").getByRole("textbox", {name:"Варіант 1"});
    assert.equal(await primaryVariant.inputValue(), "м’якої води");
    assert.equal(await field("Пов’язана фраза 2").getAttribute("lang"), "uk");
    assert.equal(await count("Основна фраза", "Заголовок матеріалу").innerText(), "2");
    assert.equal(await count("Пов’язана фраза 2", "Заголовок матеріалу").innerText(), "1");
    assert.deepEqual(reads, [true]);
    await button("Зберегти чернетку").click();
    await page.getByText("Чернетку збережено.", {exact:true}).waitFor();
    assert.equal(await primaryVariant.inputValue(), "м’якої води");
    assert.equal(await primaryVariant.isVisible(), true);
    assert.equal(await field("Пов’язана фраза 2").inputValue(), "питна вода");
    assert.equal(draftWrites[0].tag, '"8"');
    assert.equal(draftWrites[0].changes.body.seo.canonical_content_id,id(11));
    assert.equal("phrases" in draftWrites[0].changes, false);
    assert.equal("related" in draftWrites[0].changes, false);

    focus = {version:2, phrases:["Інший редактор"], related:[["Чужа пов’язана фраза"]]};
    await button("Зберегти ключові фрази").click();
    await page.getByRole("alert").filter({hasText:"Ваші правки залишилися"}).waitFor();
    assert.equal(await field("Основна фраза").inputValue(), "м’яка вода");
    assert.equal(await field("Пов’язана фраза 2").inputValue(), "питна вода");
    assert.equal(await button("Зберегти ключові фрази").isDisabled(), true);
    await button("Переглянути останні збережені фрази").click();
    await page.getByText("Інший редактор", {exact:true}).waitFor();
    await page.getByText("Чужа пов’язана фраза", {exact:true}).waitFor();
    await button("Залишити мої фрази").click();
    await button("Зберегти ключові фрази").click();
    await page.getByRole("status").filter({hasText:"Ключові фрази збережено."}).waitFor();
    const edited = {phrases:["м’яка вода","м’якої води"], related:[["садова вода","дощова вода"],["питна вода","дощова вода"]]};
    assert.deepEqual(focusWrites, [{tag:'"1"', body:edited}, {tag:'"2"', body:edited}]);
    assert.equal(draftWrites.length, 1);
    assert.deepEqual(reads, [true,true]);

    const viewer = await open(false);
    await viewer.getByText("Suggested snippet from article text", {exact:true}).waitFor();
    const viewerTabs = viewer.getByRole("navigation", {name:"Search and social metadata"});
    await viewerTabs.getByRole("button", {name:"Social"}).click();
    assert.equal(await viewer.getByRole("group", {name:"Social preview"}).locator("p").count(), 0);
    await viewerTabs.getByRole("button", {name:"General"}).click();
    await viewer.getByText("SEO focus phrases", {exact:true}).click();
    const primary = viewer.getByRole("textbox", {name:"Primary phrase", exact:true});
    await primary.waitFor();
    assert.equal(await primary.inputValue(), "м’яка вода");
    assert.equal(await primary.isDisabled(), true);
    const related = viewer.getByRole("textbox", {name:"Related phrase 2", exact:true});
    assert.equal(await related.inputValue(), "питна вода");
    assert.equal(await related.isDisabled(), true);
    assert.equal(await viewer.getByRole("button", {name:"Save focus phrases"}).count(), 0);

    await button("Вилучити пов’язану фразу 2").click();
    await button("Зберегти ключові фрази").click();
    await page.getByRole("status").filter({hasText:"Ключові фрази збережено."}).waitFor();
    assert.deepEqual(focusWrites.at(-1), {tag:'"3"', body:{...edited, related:edited.related.slice(0, 1)}});

    const longPhrase = "ї".repeat(85) + "a";
    assert.equal(Buffer.byteLength(longPhrase, "utf8"), 171);
    const imported = {phrases:edited.phrases, related:[
      ...Array.from({length:18}, (_, index) => [`Група ${index+1}`]),
      [longPhrase, "садова вода"],
    ]};
    focus = {version:5, ...imported};
    const large = await open(true, "uk-UA");
    await large.getByText("Ключові фрази для пошуку", {exact:true}).click();
    const selector = large.getByRole("combobox", {name:"Група ключових фраз"});
    await selector.waitFor();
    assert.equal(await selector.locator("option").count(), 20);
    const matches = large.getByRole("region", {name:"Збіги ключових фраз"});
    await matches.locator("dl").first().waitFor();
    assert.equal(await matches.locator("dl").count(), 1);
    assert.equal(await matches.getByText("Текст матеріалу", {exact:true}).locator("..").locator("dd").textContent(), "1");
    await selector.press("End");
    const tail = large.getByRole("textbox", {name:"Пов’язана фраза 19", exact:true});
    assert.equal(await tail.inputValue(), longPhrase);
    assert.equal(await large.getByRole("textbox", {name:"Основна фраза"}).count(), 0);
    assert.equal(await matches.locator("dl[aria-label='Пов’язана фраза 19']").count(), 1);
    assert.equal(await matches.getByText("Текст матеріалу", {exact:true}).locator("..").locator("dd").textContent(), "1");

    const saveLarge = large.getByRole("button", {name:"Зберегти ключові фрази"});
    await tail.fill("ї".repeat(128) + "a");
    assert.equal(await saveLarge.isDisabled(), true);
    const boundaryPhrase = "ї".repeat(128);
    await tail.fill(boundaryPhrase);
    assert.equal(await saveLarge.isEnabled(), true);
    await selector.selectOption("-1");
    await selector.selectOption("18");
    assert.equal(await tail.inputValue(), boundaryPhrase);
    await saveLarge.click();
    await large.getByRole("status").filter({hasText:"Ключові фрази збережено."}).waitFor();
    assert.deepEqual(focusWrites.at(-1), {tag:'"5"', body:{
      phrases:imported.phrases, related:[...imported.related.slice(0, 18),[boundaryPhrase,"садова вода"]],
    }});

    const add = large.getByRole("button", {name:"Додати пов’язану фразу"});
    for (let index = 20; index <= 32; index++) {
      await add.click();
      await large.getByRole("textbox", {name:`Пов’язана фраза ${index}`, exact:true}).fill(`Група ${index}`);
    }
    assert.equal(await add.isDisabled(), true);
    await large.getByRole("button", {name:"Вилучити пов’язану фразу 32", exact:true}).click();
    assert.equal(await selector.inputValue(), "30");
    assert.equal(await add.isEnabled(), true);
  } finally { await browser.close(); }
});
