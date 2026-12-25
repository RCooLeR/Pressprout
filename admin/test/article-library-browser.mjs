import assert from "node:assert/strict";
import test from "node:test";
import {mkdir} from "node:fs/promises";
import {join} from "node:path";
import {chromium} from "playwright";
import {andrii, article, buildDesk, growing, id, librarySession, libraryRoutes, soil} from "./content-library-fixture.mjs";

// The article list: status views with counts, sortable columns, server filters and search kept in
// the address, numbered pages with the per-page screen option, hideable columns, language states,
// safe live links, load errors, the phone layout, read-only access and the Polish pack.
test("article list views, sorts, filters, pages and keeps readable rows at every width", {timeout:90_000}, async () => {
  const desk = await buildDesk();
  const origin = "http://desk.localhost";
  const state = {requests:[], session:librarySession(), articles:[
    article(10, "Garden Zinnia", {state:"draft", owner:andrii, day:4, categories:[soil]}),
    article(11, "Apple notes", {type:1, state:"published", day:2, path:"//outside.example/not-a-local-path"}),
    article(12, "Garden Aster", {locale:"uk", state:"published", day:6, group:13, categories:[growing]}),
    article(13, "Garden Aster in English", {state:"draft", day:3, group:13, categories:[growing]}),
    article(14, "About studio", {type:1, state:"private", owner:andrii, day:8}),
    article(15, "Seed swap", {state:"scheduled", day:5}),
  ]};
  const output = process.env.PRESSPROUT_ARTICLE_PLACEMENT_OUTPUT;
  if (output) await mkdir(output, {recursive:true});
  const errors = [];
  const browser = await chromium.launch({channel:process.env.PRESSPROUT_BROWSER_CHANNEL ?? "chrome"});
  try {
    const page = await browser.newPage({locale:"en-US", viewport:{width:1440, height:1000}, timezoneId:"UTC"});
    page.setDefaultTimeout(5000);
    page.on("pageerror", error => errors.push(error.message));
    await page.route(origin + "/**", libraryRoutes(desk, state));
    const library = page.locator(".ps-article-library");
    const table = library.getByRole("table", {name:"Articles", exact:true});
    const titles = () => table.locator("tbody .ps-row-title").allTextContents();
    const lists = () => state.requests.filter(line => line.startsWith("GET /api/v1/content?"));
    const waitTitles = expected => page.waitForFunction(names => JSON.stringify(Array.from(
      document.querySelectorAll(".ps-article-library tbody .ps-row-title"), link => link.textContent)) === JSON.stringify(names), expected);
    const row = title => table.getByRole("row").filter({has:page.getByRole("link", {name:title, exact:true})});

    await page.goto(origin + "/admin/");
    await waitTitles(["Seed swap", "About studio", "Garden Aster", "Garden Zinnia", "Garden Aster in English", "Apple notes"]);
    assert.equal(lists().at(-1), "GET /api/v1/content?page=1&per_page=20");
    const views = library.getByRole("list", {name:"Filter articles by status", exact:true});
    await views.getByRole("link", {name:"Mine (4)"}).waitFor();
    assert.deepEqual(await views.getByRole("listitem").allInnerTexts(),
      ["All (6)", "Mine (4)", "Published (2)", "Drafts (2)", "Scheduled (1)", "Private (1)"]);
    assert.equal(await views.getByRole("link", {name:"All (6)"}).getAttribute("aria-current"), "page");
    assert.equal(await library.getByRole("status").filter({hasText:"Showing 6 articles"}).count(), 1);

    // Rows: state after the title, author, categories in the row's language, every edition's state, the date.
    const aster = row("Garden Aster");
    assert.equal(await aster.locator(".ps-row-title-text").getAttribute("lang"), "uk");
    assert.equal(await aster.locator(".rc-column-author").innerText(), "marta");
    assert.equal(await aster.locator(".rc-column-categories").innerText(), "Вирощування");
    assert.equal(await aster.locator(".rc-column-categories a").getAttribute("href"), `/admin/articles?category=${growing}`);
    assert.deepEqual((await aster.locator(".ps-locale-chip").allInnerTexts()).map(text => text.replace(/\s+/g, " ")), ["uk", "en draft"]);
    assert.equal(await aster.getByRole("link", {name:"en draft"}).getAttribute("href"), `/admin/articles/${id(13)}`);
    assert.equal(await row("Garden Zinnia").locator(".rc-column-title").innerText().then(text => text.includes("— Draft")), true);
    assert.equal(await row("Garden Zinnia").locator(".ps-locale-chip.is-missing").textContent(), "No uk translationuk");
    assert.equal((await row("Seed swap").locator(".rc-column-date").innerText()).replace(/\s+/g, " "), "Scheduled for Dec 5, 2026, 8:00 AM");
    assert.equal((await aster.locator(".rc-column-date").innerText()).replace(/\s+/g, " "), "Published on Nov 6, 2026, 9:30 AM");
    const view = aster.getByRole("link", {name:"View “Garden Aster” on the site", exact:true});
    assert.equal(await view.getAttribute("href"), "https://public.example/uk/entry-12");
    assert.equal(await view.getAttribute("target"), "_blank");
    assert.equal(await row("Apple notes").getByRole("link", {name:/on the site/}).count(), 0, "nonlocal paths get no live link");
    assert.equal(await row("About studio").getByRole("link", {name:/on the site/}).count(), 0, "private articles get no live link");

    // Sorting links keep the order in the address and the server sorts.
    await table.getByRole("link", {name:"Title", exact:true}).click();
    await waitTitles(["About studio", "Apple notes", "Garden Aster", "Garden Aster in English", "Garden Zinnia", "Seed swap"]);
    assert.equal(new URL(page.url()).search, "?orderby=title&order=asc");
    assert.equal(await table.getByRole("columnheader", {name:"Title", exact:true}).getAttribute("aria-sort"), "ascending");
    await table.getByRole("link", {name:"Title", exact:true}).click();
    await waitTitles(["Seed swap", "Garden Zinnia", "Garden Aster in English", "Garden Aster", "Apple notes", "About studio"]);
    assert.equal(lists().at(-1), "GET /api/v1/content?page=1&per_page=20&orderby=title&order=desc");

    // A status view, then filters applied together with Filter.
    await views.getByRole("link", {name:"Drafts (2)"}).click();
    await waitTitles(["Garden Zinnia", "Garden Aster in English"]);
    assert.equal(new URL(page.url()).search, "?status=drafts");
    await views.getByRole("link", {name:"All (6)"}).click();
    await waitTitles(["Seed swap", "About studio", "Garden Aster", "Garden Zinnia", "Garden Aster in English", "Apple notes"]);
    const filters = library.getByRole("group", {name:"Filter articles", exact:true});
    await filters.getByRole("combobox", {name:"Filter by type", exact:true}).selectOption("post");
    await filters.getByRole("combobox", {name:"Filter by category", exact:true}).selectOption({label:"Growing"});
    assert.equal(lists().length, 5, "choosing filters waits for Filter");
    await filters.getByRole("button", {name:"Filter", exact:true}).click();
    await waitTitles(["Garden Aster", "Garden Aster in English"]);
    assert.equal(lists().at(-1), `GET /api/v1/content?page=1&per_page=20&type_id=${id(1)}&category=${growing}`);
    await filters.getByRole("combobox", {name:"Filter by date", exact:true}).selectOption({label:"November 2026"});
    await filters.getByRole("combobox", {name:"Filter by owner", exact:true}).selectOption({label:"marta"});
    await filters.getByRole("combobox", {name:"Filter by language", exact:true}).selectOption("en");
    await filters.getByRole("button", {name:"Filter", exact:true}).click();
    await waitTitles(["Garden Aster in English"]);
    assert.match(lists().at(-1), /&locale=en&category=.*&author=.*&month=2026-11$/);

    // Search keeps the other filters and says what it searched for.
    await page.goto(origin + "/admin/articles?type=post");
    await library.getByRole("searchbox", {name:"Search articles", exact:true}).fill("garden");
    await library.getByRole("button", {name:"Search", exact:true}).click();
    await waitTitles(["Garden Aster", "Garden Zinnia", "Garden Aster in English"]);
    assert.equal(lists().at(-1), `GET /api/v1/content?page=1&per_page=20&type_id=${id(1)}&q=garden`);
    await library.getByText("Search results for “garden”").waitFor();
    await library.getByRole("searchbox", {name:"Search articles", exact:true}).fill("no-such-title");
    await library.getByRole("button", {name:"Search", exact:true}).click();
    await table.getByText("No articles found.", {exact:true}).waitFor();
    await library.getByRole("link", {name:"Clear filters", exact:true}).click();
    await waitTitles(["Seed swap", "About studio", "Garden Aster", "Garden Zinnia", "Garden Aster in English", "Apple notes"]);
    assert.equal(new URL(page.url()).search, "");

    // Screen options: two per page gives numbered pages; hidden columns stay hidden after a reload.
    await library.getByRole("button", {name:"Screen options", exact:true}).click();
    await library.getByRole("spinbutton", {name:"Number of items per page", exact:true}).fill("2");
    await library.getByRole("form", {name:"Screen options"}).getByRole("button", {name:"Apply", exact:true}).click();
    await waitTitles(["Seed swap", "About studio"]);
    assert.equal(lists().at(-1), "GET /api/v1/content?page=1&per_page=2");
    await library.locator(".rc-tablenav-top").getByText("6 items", {exact:true}).waitFor();
    await library.locator(".rc-tablenav-top").getByRole("link", {name:"Next page", exact:true}).click();
    await waitTitles(["Garden Aster", "Garden Zinnia"]);
    assert.equal(new URL(page.url()).search, "?paged=2");
    assert.equal(await library.locator(".rc-tablenav-top .rc-pagination-current").innerText(), "2 of 3");
    await library.getByRole("checkbox", {name:"Owner", exact:true}).uncheck();
    assert.equal(await table.getByRole("columnheader", {name:"Owner", exact:true}).count(), 0);
    await page.reload();
    await waitTitles(["Garden Aster", "Garden Zinnia"]);
    assert.equal(await table.getByRole("columnheader", {name:"Owner", exact:true}).count(), 0);
    await library.getByRole("button", {name:"Screen options", exact:true}).click();
    await library.getByRole("checkbox", {name:"Owner", exact:true}).check();
    await library.getByRole("spinbutton", {name:"Number of items per page", exact:true}).fill("20");
    await library.getByRole("form", {name:"Screen options"}).getByRole("button", {name:"Apply", exact:true}).click();
    await page.waitForURL(url => url.search === "");
    await waitTitles(["Seed swap", "About studio", "Garden Aster", "Garden Zinnia", "Garden Aster in English", "Apple notes"]);
    await library.getByRole("button", {name:"Screen options", exact:true}).click();

    // Opening an article and returning with "All articles" keeps the list without reading it again.
    await row("Garden Aster").getByRole("link", {name:"Garden Aster", exact:true}).click();
    await page.getByRole("textbox", {name:"Title", exact:true}).waitFor();
    assert.equal(await page.getByRole("textbox", {name:"Title", exact:true}).inputValue(), "Garden Aster");
    const before = lists().length;
    await page.getByRole("button", {name:"All articles", exact:true}).click();
    await table.waitFor();
    assert.equal(lists().length, before);
    assert.equal(await table.locator('a[aria-current="true"]').innerText(), "Garden Aster");
    await library.getByRole("button", {name:"Return to editor", exact:true}).waitFor();

    // A failed read keeps the address and offers Retry.
    state.failNext = true;
    await page.goto(origin + "/admin/articles?status=published");
    await library.getByRole("alert").filter({hasText:"Temporarily unavailable."}).waitFor();
    await library.getByRole("button", {name:"Retry", exact:true}).click();
    await waitTitles(["Garden Aster", "Apple notes"]);
    if (output) await page.screenshot({path:join(output, "list-1440.png"), fullPage:true});

    // Every width keeps the page inside the viewport; phones show titles with a details button.
    await page.goto(origin + "/admin/");
    await waitTitles(["Seed swap", "About studio", "Garden Aster", "Garden Zinnia", "Garden Aster in English", "Apple notes"]);
    for (const width of [2400, 1440, 880, 390]) {
      await page.setViewportSize({width, height:1000});
      await page.mouse.move(1, 1);
      assert.equal(await page.evaluate(() => document.documentElement.scrollWidth > innerWidth), false, `no page scroll at ${width}`);
      const heading = await library.getByRole("heading", {name:"Articles", exact:true}).boundingBox();
      const create = await library.getByRole("button", {name:"New article", exact:true}).boundingBox();
      if (width >= 880) assert.ok(create.x >= heading.x + heading.width && create.x - heading.x - heading.width <= 24, "Add new sits beside the title");
      if (output) await page.screenshot({path:join(output, `list-${width}.png`), fullPage:true});
    }
    assert.equal(await aster.locator(".rc-column-author").isVisible(), false);
    await aster.getByRole("button", {name:"Show more details", exact:true}).click();
    assert.equal(await aster.locator(".rc-column-author").isVisible(), true);
    const box = await aster.getByRole("link", {name:"Garden Aster", exact:true}).boundingBox();
    assert.ok(box.x >= 0 && box.x + box.width <= 390);

    // Polish: views and headings come from the list's catalogs.
    await page.setViewportSize({width:1440, height:1000});
    await page.mouse.move(1, 1);
    await page.getByRole("combobox", {name:"Interface language", exact:true}).selectOption("pl");
    await library.getByRole("heading", {name:"Artykuły", exact:true}).waitFor();
    await library.getByRole("link", {name:"Wszystkie (6)"}).waitFor();
    await library.getByRole("table", {name:"Artykuły", exact:true}).getByRole("columnheader", {name:"Tytuł"}).waitFor();
    await page.getByRole("combobox", {name:"Język interfejsu", exact:true}).selectOption("en");

    // SEO reads drafts without edit or publication rights: no creation, no checkboxes, no quick edit or Trash.
    state.session = librarySession({capabilities:["seo"]});
    await page.goto(origin + "/admin/");
    await waitTitles(["Seed swap", "About studio", "Garden Aster", "Garden Zinnia", "Garden Aster in English", "Apple notes"]);
    assert.equal(await library.getByRole("button", {name:"New article"}).count(), 0);
    assert.equal(await table.getByRole("checkbox").count(), 0);
    assert.equal(await views.getByRole("link", {name:/^Trash/}).count(), 0);
    assert.equal(await aster.getByRole("button", {name:/Quick edit/}).count(), 0);
    await aster.getByRole("link", {name:"View draft", exact:true}).click();
    assert.equal(await page.getByRole("textbox", {name:"Title", exact:true}).isDisabled(), true);
    assert.deepEqual(errors, []);
  } finally {
    await browser.close();
  }
});

test("ownership transfer previews the recipient and keeps skipped articles under their owner", {timeout:120000}, async () => {
  const desk = await buildDesk();
  const origin = "http://desk.localhost";
  const articles = [article(10,"On schedule",{state:"scheduled"}),article(11,"Being reviewed",{}),article(12,"Changed draft",{})];
  const state = {requests:[], session:librarySession({capabilities:["content","publish","users"]}), articles};
  const browser = await chromium.launch({channel:process.env.PRESSPROUT_BROWSER_CHANNEL ?? "chrome"});
  try {
    const page = await browser.newPage({locale:"en-US"});
    await page.route(origin + "/**", libraryRoutes(desk, state));
    await page.route(origin + "/api/v1/users?**", route => route.fulfill({json:{items:[{user_id:andrii,username:"andrii",display_name:"Andrii"}]}}));
    const changes=[];
    await page.route(origin + "/api/v1/content/*/owner", route => {
      const request=route.request();
      const item=articles.find(row=>request.url().endsWith("/"+row.content_id+"/owner"));
      changes.push([request.method(),request.headers()["if-match"],request.postDataJSON().owner_id]);
      if (item===articles[1]) return route.fulfill({status:422,json:{title:"Complete the pending review before changing the owner."}});
      if (item===articles[2]) return route.fulfill({status:412,json:{title:"Changed"}});
      item.owner_id=andrii;
      return route.fulfill({status:204});
    });
    await page.goto(origin+"/admin/articles?author="+state.session.user_id);
    const library=page.locator(".ps-article-library");
    await library.getByRole("checkbox",{name:"Select all"}).first().check();
    await library.getByRole("combobox",{name:"Bulk actions"}).first().selectOption("transfer");
    await library.locator(".rc-bulk-actions").getByRole("button",{name:"Apply"}).first().click();
    await library.getByRole("combobox",{name:"New owner"}).selectOption(andrii);
    await library.getByRole("button",{name:"Transfer 3 selected to Andrii (andrii)"}).click();
    await library.getByText("Complete the pending review before changing the owner.",{exact:false}).waitFor();
    await library.getByText("The article changed. Reload the list and try again.",{exact:false}).waitFor();
    await library.locator("tbody").getByText("On schedule").waitFor({state:"detached"});
    assert.equal(await library.locator("tbody .ps-row-title").count(),2);
    assert.deepEqual(changes,articles.map(item=>["PUT",'"'+item.version+'"',andrii]));
  } finally {await browser.close();}
});

test("duplicate type keys disambiguate in list, menu and new drafts, and keys with dots stay selected", {timeout:90_000}, async () => {
  const desk = await buildDesk();
  const origin = "http://dup-types.localhost";
  const corePage = {type_id:id(1), namespace:"core", key:"page", label:"Page"};
  const cataloguePage = {type_id:id(2), namespace:"library", key:"page", label:"Catalogue page", settings:{plural_label:"Catalogue pages"}};
  const dottedType = {type_id:id(3), namespace:"site", key:"custom.item", label:"Custom item"};
  const state = {
    requests:[],
    types:[corePage, cataloguePage, dottedType],
    session:librarySession({site_languages:{default:"en", locales:["en"]}}),
    articles:[
      {...article(10, "Built-in page", {day:4}), type_id:corePage.type_id, type_key:corePage.key},
      {...article(11, "Catalogue entry", {day:5}), type_id:cataloguePage.type_id, type_key:cataloguePage.key},
    ],
  };
  const errors = [];
  const browser = await chromium.launch({channel:process.env.PRESSPROUT_BROWSER_CHANNEL ?? "chrome"});
  try {
    const page = await browser.newPage({locale:"en-US", viewport:{width:1440, height:1000}});
    page.setDefaultTimeout(6000);
    page.on("pageerror", error => errors.push(error.message));
    await page.route(origin + "/**", libraryRoutes(desk, state));

    // Opening an ambiguous short key in the list asks the reader to choose instead of mixing both types.
    await page.goto(origin + "/admin/articles?type=page");
    await page.getByText("More than one content type uses “page”. Choose a type to view its articles.").waitFor();
    assert.equal(state.requests.some(line => line.startsWith("GET /api/v1/content?")), false);
    await page.getByRole("link", {name:"Catalogue pages (library/page)", exact:true}).click();
    await page.locator(".ps-article-library tbody .ps-row-title").filter({hasText:"Catalogue entry"}).waitFor();
    assert.equal(await page.locator(".ps-article-library tbody .ps-row-title").count(), 1);
    assert.ok(state.requests.some(line => line.includes(`GET /api/v1/content?page=1&per_page=20&type_id=${cataloguePage.type_id}`)));
    assert.ok(state.requests.some(line => line.includes(`GET /api/v1/content/filters?type_id=${cataloguePage.type_id}`)));

    // Opening Add new with an ambiguous short key asks the reader to choose; choosing library/page saves with its type_id.
    await page.goto(origin + "/admin/articles/new?type=page");
    await page.getByText("More than one content type uses “page”. Choose which type to create.").waitFor();
    await page.getByRole("link", {name:"Catalogue page (library/page)", exact:true}).click();
    await page.waitForFunction(expected => document.querySelector('select[aria-label="Content type"]')?.value === expected, cataloguePage.type_id);
    await page.getByRole("textbox", {name:"Title", exact:true}).fill("Second catalogue entry");
    await page.getByRole("button", {name:"Create draft", exact:true}).click();
    await page.getByText("Draft created.").waitFor();
    assert.equal(state.created.at(-1).type_id, cataloguePage.type_id);

    // A type key containing a dot stays selected on direct navigation to /admin/articles/new?type=custom.item.
    await page.goto(origin + "/admin/articles/new?type=custom.item");
    await page.waitForFunction(expected => document.querySelector('select[aria-label="Content type"]')?.value === expected, dottedType.type_id);
    await page.getByRole("textbox", {name:"Title", exact:true}).fill("Dotted item");
    await page.getByRole("button", {name:"Create draft", exact:true}).click();
    await page.getByText("Draft created.").waitFor();
    assert.equal(state.created.at(-1).type_id, dottedType.type_id);

    assert.deepEqual(errors, []);
  } finally {
    await browser.close();
  }
});
