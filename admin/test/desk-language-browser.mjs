import assert from "node:assert/strict";
import test from "node:test";
import {readFile} from "node:fs/promises";
import {fileURLToPath} from "node:url";
import {build} from "esbuild";
import {deskSassPlugin} from "../styles.mjs";
import {chromium} from "playwright";
import {menuEntry, openMenuEntry, reloadDesk} from "./desk-menu.mjs";

test("the publishing desk switches interface language without changing the current draft or grants", {timeout:60_000}, async () => {
  const ukrainian = JSON.parse(await readFile(new URL("../src/locales/uk.json", import.meta.url), "utf8"));
  const campaignText = key => ukrainian["editorial-campaigns"][key];
  const reviewText = key => ukrainian["editorial-review"][key];
  assert.notEqual(campaignText("Publication campaigns"), "Publication campaigns");
  assert.notEqual(reviewText("Editorial reviews"), "Editorial reviews");
  const {outputFiles} = await build({
    entryPoints:[fileURLToPath(new URL("../src/main.tsx", import.meta.url))],
    bundle:true, platform:"browser", format:"esm", write:false, jsx:"automatic",
  });
  const {outputFiles:styles} = await build({absWorkingDir:fileURLToPath(new URL("../",import.meta.url)),
    entryPoints:["styles/desk.scss"],plugins:[deskSassPlugin()],bundle:true,write:false,external:["/admin/*"]});
  const css = styles[0].text;
  const origin = "http://desk.localhost";
  const id = number => `00000000-0000-4000-8000-${String(number).padStart(12, "0")}`;
  const type = {type_id:id(9), key:"article", label:"Article"};
  const article = {
    content_id:id(1), type_id:type.type_id, version:1, draft_revision:1, published_revision:0,
    title:"Новини редакції", locale:"uk", slug:"news", values:[], schema_version:1,
    body:{format:"pressprout.blocks", version:1, excerpt:"Початковий уривок.", seo:{description:"Окремий опис."},
      extension:{details:["opaque", {preserved:true}]}, blocks:[{id:id(10), type:"core.paragraph", version:1, attrs:{text:"Перший абзац."}}]},
  };
  const articles = [article, ...["English edition", "Second edition", "Third edition", "Fourth edition"].map((title, index) =>
    ({...article, content_id:id(index + 2), locale:"en", title}))];
  const legacyBody = [{type:"extension.record", details:{text:"Original legacy content."}}];
  articles[4].body = legacyBody;
  const contentPath = "/api/v1/content";
  const articlePath = `${contentPath}/${article.content_id}`;
  const schedulePath = `${contentPath}/${articles[1].content_id}/schedule`;
  const calendarPath = "/api/v1/editorial-calendar";
  const timezoneId = "America/New_York";
  const requests = [];
  const writes = [];
  let scheduled;
  const pageErrors = [];
  let holdSearch;
  const searchStarted = new Promise(resolve => { holdSearch = resolve; });
  let releaseSearch;
  const searchReady = new Promise(resolve => { releaseSearch = resolve; });
  const browser = await chromium.launch({channel:process.env.PRESSPROUT_BROWSER_CHANNEL ?? "chrome"});
  try {
    const openDesk = async (role, locale, viewport) => {
      const context = await browser.newContext({locale, viewport, timezoneId});
      await context.route(origin + "/**", async route => {
        const request = route.request();
        const {pathname:path, searchParams} = new URL(request.url());
        const method = request.method();
        const limited = role === "translator";
        if (/^\/admin\/[^.]*$/.test(path)) return route.fulfill({contentType:"text/html",
          body:'<!doctype html><html lang="en"><meta name="viewport" content="width=device-width, initial-scale=1"><link rel="stylesheet" href="/admin.css"><body class="ps-admin"><div id="pressprout-admin"></div><script type="module" src="/bundle.js"></script></body></html>'});
        if (path === "/admin.css") return route.fulfill({contentType:"text/css", body:css});
        if (path === "/bundle.js") return route.fulfill({contentType:"application/javascript", body:outputFiles[0].text});
        requests.push({role, path, method, query:searchParams.toString()});
        if (path === "/api/v1/session") return route.fulfill({json:{
          username:role, role, site_id:id(6), user_id:id(limited ? 7 : 8), public_origin:"https://public.example",
          capabilities:["content", ...(limited ? [] : ["publish", "seo","media","menus","taxonomy","discussion","forms","themes","analytics","downloads","users","settings"])],
          ...(limited ? {locale:"uk"} : {}),
        }});
        if (path === "/api/v1/types") return route.fulfill({json:{items:[type]}});
        if (path === "/api/v1/types/" + type.type_id) return route.fulfill({json:{version:1, definition:{...type, fields:[]}}});
        if (path === schedulePath && method === "PUT") {
          scheduled = {body:request.postDataJSON(), version:request.headers()["if-match"]};
          return route.fulfill({json:{...scheduled.body, generation:1, state:"pending"}});
        }
        if (path.endsWith("/schedule") && method === "GET") {
          assert.equal(searchParams.get("optional"), "true");
          return route.fulfill({status:204});
        }
        if (path === calendarPath) return route.fulfill({json:{items:searchParams.get("locale") === "en" && scheduled ? [{
          ...scheduled.body, schedule_id:id(11), content_id:articles[1].content_id, title:articles[1].title, locale:"en", state:"pending",
        }] : []}});
        if (path === contentPath) {
          if (limited) {
            if (searchParams.has("q")) { holdSearch(); await searchReady; }
            return route.fulfill({json:{items:[article]}});
          }
          return route.fulfill({json:{items:articles, total:articles.length}});
        }
        const candidate = articles.find(item => path === `${contentPath}/${item.content_id}`);
        if (candidate && (!limited || candidate === article)) {
          if (method === "GET") return route.fulfill({json:candidate});
          if (method === "PUT") {
            const changes = request.postDataJSON();
            writes.push({role, path, changes});
            Object.assign(candidate, changes, {version:candidate.version + 1, draft_revision:candidate.draft_revision + 1});
            return route.fulfill({json:candidate});
          }
        }
        return route.fulfill({json:{items:[], layouts:[]}});
      });
      const page = await context.newPage();
      page.on("pageerror", error => pageErrors.push(error));
      page.setDefaultTimeout(5_000);
      await page.clock.setFixedTime(new Date("2026-10-01T12:00:00Z"));
      await page.goto(origin + "/admin/");
      return page;
    };
    const button = (page, name) => page.getByRole("button", {name, exact:true});
    const field = (page, name) => page.getByLabel(name, {exact:true});
    const selectLanguage = (page, name) => page.getByRole("combobox", {name, exact:true});
    const status = (page, text) => page.locator(".ps-article-library").getByRole("status").filter({hasText:text});
    const language = page => page.locator("html").getAttribute("lang");
    const translator = await openDesk("translator", "uk-UA", {width:320, height:860});
    await status(translator, "Показано 1 статтю").waitFor();
    assert.equal(await language(translator), "uk");
    // Content within one language includes creating articles in it.
    assert.equal(await button(translator, "Нова стаття").count(), 1);
    assert.equal(await menuEntry(translator, "Кошик").count(), 0);
    assert.equal(await menuEntry(translator, "Діагностика").count(), 0);
    assert.equal(await translator.locator(".ps-article-library tbody tr").count(), 1);
    assert.equal(await translator.locator(".ps-article-library strong").getAttribute("lang"), "uk");
    assert.equal(await translator.locator(".ps-topbar").evaluate(header => header.scrollWidth <= header.clientWidth + 1), true);
    await translator.locator(".ps-article-library").getByText(article.title, {exact:true}).click();
    const title = field(translator, "Назва");
    const paragraph = field(translator, "Текст матеріалу");
    const originalExcerpt = field(translator, "Уривок (необов’язково)");
    assert.equal(await originalExcerpt.inputValue(), "Початковий уривок.");
    assert.equal(await originalExcerpt.getAttribute("lang"), "uk");
    const excerptText = "Новий уривок.\nДругий рядок.";
    await originalExcerpt.fill(excerptText);
    await title.fill("Оновлені новини");
    await paragraph.fill("Оновлений абзац.");
    assert.equal(await title.getAttribute("lang"), "uk");
    const languageSelect = translator.locator(".ps-desk-language select");
    await languageSelect.selectOption("ar");
    await translator.locator('html[lang="ar"][dir="rtl"]').waitFor();
    const draftTitle = translator.locator(".ps-article-title textarea[lang=uk]");
    assert.equal(await draftTitle.inputValue(), "Оновлені новини");
    assert.equal(await draftTitle.evaluate(element => getComputedStyle(element).direction), "ltr");
    await languageSelect.selectOption("uk");
    await translator.locator('html[lang="uk"][dir="ltr"]').waitFor();
    assert.equal(await field(translator, "Мова матеріалу").count(), 0);
    await button(translator, "Усі статті").click();
    await field(translator, "Пошук статей").fill("Новини");
    await button(translator, "Шукати").click();
    await searchStarted;
    await status(translator, "Завантаження статей…").waitFor();
    await selectLanguage(translator, "Мова інтерфейсу").selectOption("en");
    await status(translator, "Loading articles…").waitFor();
    assert.equal(await language(translator), "en");
    assert.equal(await field(translator, "Search articles").inputValue(), "Новини");
    releaseSearch();
    await status(translator, "Showing 1 article").waitFor();
    assert.equal(await translator.locator(".ps-article-library .ps-row-title[aria-current]").count(), 1);
    await button(translator, "Return to editor").click();
    assert.equal(await field(translator, "Title").inputValue(), "Оновлені новини");
    assert.equal(await field(translator, "Title").getAttribute("lang"), "uk");
    assert.equal(await field(translator, "Article body").innerText(), "Оновлений абзац.");
    assert.equal(await field(translator, "Article body").getAttribute("lang"), "uk");
    const excerpt = field(translator, "Excerpt (optional)");
    assert.equal(await excerpt.inputValue(), excerptText);
    const received = requests.filter(({role, path}) => role === "translator" &&
      [contentPath, articlePath, "/api/v1/session", "/api/v1/types"].includes(path)).map(({path, query}) => `${path}?${query}`);
    const expected = ["/api/v1/session?", "/api/v1/types?limit=100", `${contentPath}?page=1&per_page=20`, `${articlePath}?`,
      `${contentPath}?${new URLSearchParams({page:"1", per_page:"20", q:"Новини"})}`];
    assert.deepEqual(received.sort(), expected.sort());
    await button(translator, "Save draft").click();
    await translator.getByText("Draft saved.", {exact:true}).waitFor();
    assert.equal(writes.length, 1);
    assert.equal(writes[0].role, "translator");
    assert.equal(writes[0].path, articlePath);
    assert.equal(writes[0].changes.title, "Оновлені новини");
    assert.equal(writes[0].changes.body.blocks[0].attrs.text, "Оновлений абзац.");
    assert.equal(writes[0].changes.body.excerpt, excerptText);
    assert.deepEqual(writes[0].changes.body.seo, {description:"Окремий опис."});
    assert.deepEqual(writes[0].changes.body.extension, {details:["opaque", {preserved:true}]});
    assert.equal("locale" in writes[0].changes, false);
    await reloadDesk(translator);
    await status(translator, "Showing 1 article").waitFor();
    assert.equal(await language(translator), "en");
    await translator.locator(".ps-article-library").getByText("Оновлені новини", {exact:true}).click();
    assert.equal(await excerpt.inputValue(), excerptText);
    await excerpt.fill("я".repeat(8193));
    assert.equal(await excerpt.evaluate(input => input.validationMessage), "Use at most 16384 UTF-8 bytes.");
    await button(translator, "Save draft").click();
    assert.equal(writes.length, 1);
    await excerpt.fill(" ");
    assert.equal(await excerpt.inputValue(), "");
    await button(translator, "Save draft").click();
    await translator.getByText("Draft saved.", {exact:true}).waitFor();
    assert.equal(writes.length, 2);
    const {excerpt:previousExcerpt, ...clearedBody} = writes[0].changes.body;
    assert.deepEqual(writes[1].changes.body, clearedBody);
    await selectLanguage(translator, "Interface language").selectOption("auto");
    await button(translator, "Усі статті").click();
    await status(translator, "Показано 1 статтю").waitFor();

    // Browser preferences, explicit language selection and Browser default all
    // update the document direction, including returning from RTL to LTR.
    for (const locale of ["ar-EG", "fa-IR", "he-IL"]) {
      const rtlDesk = await openDesk("publisher", locale, {width:320, height:860});
      await rtlDesk.locator('html[dir="rtl"]').waitFor();
      assert.equal(await language(rtlDesk), new Intl.Locale(locale).language);
      const choice = rtlDesk.locator(".ps-desk-language select");
      await choice.selectOption("en");
      await rtlDesk.locator('html[lang="en"][dir="ltr"]').waitFor();
      await choice.selectOption("auto");
      await rtlDesk.locator('html[dir="rtl"]').waitFor();
      assert.equal(await language(rtlDesk), new Intl.Locale(locale).language);
      await rtlDesk.context().close();
    }

    const publisher = await openDesk("publisher", "sw-KE", {width:320, height:860});
    await status(publisher, "Showing 5 articles").waitFor();
    assert.equal(await language(publisher), "en");
    await selectLanguage(publisher, "Interface language").selectOption("uk");
    await status(publisher, "Показано 5 статей").waitFor();
    assert.equal(await publisher.locator(".ps-topbar").evaluate(header => header.scrollWidth <= header.clientWidth + 1), true);
    await publisher.locator(".ps-article-library").getByText("Fourth edition", {exact:true}).click();
    const legacyJSON = field(publisher, "Текст статті у форматі JSON");
    assert.deepEqual(JSON.parse(await legacyJSON.inputValue()), legacyBody);
    assert.equal(await field(publisher, "Уривок (необов’язково)").count(), 0);
    await field(publisher, "Назва").fill("Legacy edition");
    await button(publisher, "Зберегти чернетку").click();
    await publisher.getByText("Чернетку збережено.", {exact:true}).waitFor();
    assert.equal(writes.length, 3);
    assert.deepEqual(writes[2].changes.body, legacyBody);
    await button(publisher, "Усі статті").click();
    const englishTitle = publisher.locator(".ps-article-library").getByText(articles[1].title, {exact:true});
    assert.equal(await englishTitle.getAttribute("lang"), "en");
    await englishTitle.click();
    assert.equal(await field(publisher, "Назва").inputValue(), articles[1].title);
    assert.equal(await field(publisher, "Назва").getAttribute("lang"), "en");
    await publisher.getByRole("heading", {name:"Редагувати: Article", exact:true}).waitFor();

    const reads = path => requests.filter(request => request.role === "publisher" && request.path === path && request.method === "GET");
    const due = "2026-11-01T01:30";
    const earlier = "2026-11-01T05:30:00.000Z";
    const later = "2026-11-01T06:30:00.000Z";
    const schedule = publisher.locator(".ps-schedule");
    await field(publisher, "Шлях").fill("/english-edition");
    await schedule.getByText("Запланувати публікацію", {exact:true}).click();
    await field(publisher, "Час публікації").fill(due);
    const occurrence = publisher.getByRole("combobox", {name:/Момент часу/});
    assert.deepEqual(await occurrence.locator("option").allTextContents(), [
      "Виберіть момент часу", "Перший раз (UTC-04:00)", "Другий раз (UTC-05:00)",
    ]);
    assert.deepEqual(await occurrence.locator("option").evaluateAll(options => options.map(option => option.value)), ["", earlier, later]);
    await occurrence.selectOption(later);
    assert.equal(reads(schedulePath).length, 1);
    await selectLanguage(publisher, "Мова інтерфейсу").selectOption("en");
    const englishOccurrence = publisher.getByRole("combobox", {name:/Occurrence/});
    assert.equal(await englishOccurrence.inputValue(), later);
    assert.equal(await field(publisher, "Publish at").inputValue(), due);
    assert.equal(await field(publisher, "Path").inputValue(), "/english-edition");
    assert.equal(reads(schedulePath).length, 1);
    await selectLanguage(publisher, "Interface language").selectOption("uk");
    assert.equal(await occurrence.inputValue(), later);
    await button(publisher, "Запланувати").click();
    await schedule.getByRole("status").filter({hasText:"Публікацію заплановано."}).waitFor();
    assert.equal(scheduled.version, '"1"');
    assert.equal(scheduled.body.action, "publish");
    assert.equal(scheduled.body.path, "/english-edition");
    assert.equal(scheduled.body.visibility, "public");
    assert.equal(scheduled.body.due_at, later);
    assert.equal(scheduled.body.timezone, timezoneId);
    assert.equal(scheduled.body.revision, 1);
    assert.equal(scheduled.body.expected_generation, 0);
    assert.equal(reads(schedulePath).length, 1);

    await field(publisher, "Шлях").fill("");
    // On a narrow screen the destinations fold behind the menu button.
    assert.equal(await menuEntry(publisher, "Календар").isVisible(), false);
    await button(publisher, "Меню").click();
    // The phone drawer shows only the current section's items.
    await menuEntry(publisher, "Редакція").click();
    await button(publisher, "Меню").click();
    await menuEntry(publisher, "Календар").click();
    await publisher.getByRole("heading", {name:"Редакційний календар", exact:true}).waitFor();
    assert.equal(await button(publisher, "Меню").getAttribute("aria-expanded"), "false");
    await field(publisher, "Від").fill("2026-11-01");
    await field(publisher, "До включно").fill("2026-11-02");
    const calendarZone = name => publisher.locator(".ps-calendar-filters").getByRole("combobox", {name, exact:true});
    await calendarZone("Часовий пояс").selectOption("Europe/Kyiv");
    await field(publisher, "Мова матеріалу").fill("en");
    await button(publisher, "Показати за період").click();
    const calendarArticle = button(publisher, articles[1].title);
    await calendarArticle.waitFor();
    assert.equal(await calendarArticle.getAttribute("lang"), "en");
    assert.equal(reads(calendarPath).length, 2);
    const query = new URLSearchParams(reads(calendarPath)[1].query);
    assert.equal(query.get("timezone"), "Europe/Kyiv");
    assert.equal(query.get("locale"), "en");
    assert.equal(query.get("from"), "2026-11-01");
    assert.equal(query.get("through"), "2026-11-02");
    const campaigns = publisher.getByText(campaignText("Publication campaigns"), {exact:true});
    assert.equal(await campaigns.evaluate(summary => summary.closest("[lang]").lang), "uk");
    await campaigns.click();
    await button(publisher, campaignText("Plan campaign")).click();
    await field(publisher, campaignText("Campaign name")).fill("Autumn publication");
    const campaignReads = reads("/api/v1/editorial-campaigns").length;
    await selectLanguage(publisher, "Мова інтерфейсу").selectOption("en");
    await publisher.getByRole("heading", {name:"Editorial calendar", exact:true}).waitFor();
    assert.equal(await field(publisher, "Campaign name").inputValue(), "Autumn publication");
    assert.equal(reads("/api/v1/editorial-campaigns").length, campaignReads);
    assert.equal(await calendarZone("Time zone").inputValue(), "Europe/Kyiv");
    assert.equal(await field(publisher, "Locale").inputValue(), "en");
    assert.equal(await field(publisher, "From").inputValue(), "2026-11-01");
    assert.equal(await field(publisher, "Through").inputValue(), "2026-11-02");
    assert.equal(await calendarArticle.getAttribute("lang"), "en");
    assert.equal(reads(calendarPath).length, 2);
    await selectLanguage(publisher, "Interface language").selectOption("uk");
    assert.equal(await field(publisher, campaignText("Campaign name")).inputValue(), "Autumn publication");
    assert.equal(await calendarZone("Часовий пояс").inputValue(), "Europe/Kyiv");
    assert.equal(reads(calendarPath).length, 2);

    await button(publisher, "Меню").click();
    await openMenuEntry(publisher, "Рецензування");
    const pane = publisher.getByRole("heading", {name:reviewText("Editorial reviews"), exact:true});
    await pane.waitFor();
    assert.equal(await pane.evaluate(heading => heading.closest("[lang]").lang), "uk");
    await publisher.getByText(reviewText("No reviews match these filters."), {exact:true}).waitFor();
    await field(publisher, reviewText("Assigned to me")).check();
    await publisher.getByText(reviewText("No reviews match these filters."), {exact:true}).waitFor();
    const reviewReads = reads("/api/v1/reviews").length;
    await selectLanguage(publisher, "Мова інтерфейсу").selectOption("en");
    await publisher.getByRole("heading", {name:"Editorial reviews", exact:true}).waitFor();
    assert.equal(await field(publisher, "Assigned to me").isChecked(), true);
    assert.equal(reads("/api/v1/reviews").length, reviewReads);
    await selectLanguage(publisher, "Interface language").selectOption("uk");
    assert.equal(await language(publisher), "uk");
    assert.deepEqual(pageErrors, []);
  } catch (error) {
    if (pageErrors.length) throw new AggregateError([error, ...pageErrors], "The desk reported a browser error");
    throw error;
  } finally {
    releaseSearch();
    await browser.close();
  }
});

test("language catalog failure retains the current language and supports keyboard retry", {timeout:120_000}, async () => {
  const root = fileURLToPath(new URL("../", import.meta.url));
  const {outputFiles} = await build({
    absWorkingDir:root, bundle:true, write:false, jsx:"automatic", format:"esm", splitting:true, outdir:"out",
    stdin:{resolveDir:root, loader:"tsx", contents:`
      import {createRoot} from "react-dom/client";
      import {DeskLanguageProvider, DeskLanguageSelect} from "./src/desk-language";
      import {ArticleSyndication} from "./src/syndication";
      createRoot(document.getElementById("root")).render(<DeskLanguageProvider>
        <DeskLanguageSelect/>
        <ArticleSyndication id="article" locale="en" canEdit disabled={false} onChanged={async () => {}}/>
      </DeskLanguageProvider>);`},
  });
  const browser = await chromium.launch({channel:process.env.PRESSPROUT_BROWSER_CHANNEL ?? "chrome"});
  try {
    // Start in English so the mocked failure is the first load of each catalog.
    const context = await browser.newContext({locale:"en-US"});
    const page = await context.newPage();
    page.setDefaultTimeout(12000);
    const failed = new Set();
    await page.context().route("http://desk.localhost/**", async route => {
      const path = new URL(route.request().url()).pathname;
      if (path === "/") return route.fulfill({contentType:"text/html", body:'<div id="root"></div><script type="module" src="/stdin.js"></script>'});
      if (path.endsWith("/syndication")) return route.fulfill({json:{}});
      if (/^\/(ar|uk)-/.test(path) && !failed.has(path)) {
        failed.add(path);
        return route.fulfill({status:503, body:"Unavailable"});
      }
      const file = outputFiles.find(file => file.path.replaceAll("\\", "/").endsWith(path));
      return file ? route.fulfill({contentType:"text/javascript", body:file.text}) : route.fulfill({status:404});
    });
    await page.goto("http://desk.localhost/");
    const select = page.locator("select").first();
    const retry = async (tag, dir) => {
      const before = await page.locator("html").getAttribute("lang");
      await select.selectOption(tag);
      const button = page.locator('[role="alert"] button');
      await button.waitFor();
      assert.equal(await select.inputValue(), before);
      await button.press("Enter");
      await page.locator(`html[lang="${tag}"][dir="${dir}"]`).waitFor();
      assert.equal(await select.inputValue(), tag);
      assert.equal(await select.evaluate(input => document.activeElement === input), true);
    };
    await retry("ar", "rtl");
    await select.selectOption("en");
    await page.getByText("Signed syndication", {exact:true}).click();
    await page.getByLabel("Signed proposal", {exact:true}).setInputFiles({name:"test.json", mimeType:"application/json", buffer:Buffer.from("{}")});
    await page.getByText("Choose a version 1 Pressprout signed proposal.").waitFor();
    await retry("uk", "ltr");
    const other = await page.context().newPage();
    await other.goto("http://desk.localhost/");
    await other.locator("select").first().selectOption("en");
    await page.getByText("Choose a version 1 Pressprout signed proposal.").waitFor();
    await other.locator("select").first().selectOption("uk");
    await page.getByText("Виберіть підписану пропозицію Pressprout версії 1.").waitFor();
    await page.getByText("Підписана синдикація").waitFor();
  } finally { await browser.close(); }
});
