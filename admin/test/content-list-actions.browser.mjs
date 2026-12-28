import assert from "node:assert/strict";
import test from "node:test";
import {chromium} from "playwright";
import {article, buildDesk, id, librarySession, libraryRoutes} from "./content-library-fixture.mjs";

// The list's writes: quick edit (title, slug, status, schedule) with Escape and conflicts, bulk
// edit of the status, bulk Trash with restore from the notice, and the Trash screen's restore.
test("quick edit, bulk edit and Trash change articles from the list", {timeout:90_000}, async () => {
  const desk = await buildDesk();
  const origin = "http://actions.localhost";
  const state = {requests:[], session:librarySession(), articles:[
    article(20, "Garden Zinnia", {state:"draft", day:4}),
    article(21, "Garden Aster", {locale:"uk", state:"published", day:6}),
    article(22, "Cover crops", {state:"draft", day:3}),
    article(23, "About studio", {type:1, state:"private", day:8}),
    article(24, "Old notice", {state:"draft", day:1}),
    article(25, "Garden tours", {type:1, state:"draft", day:2}),
  ]};
  const errors = [];
  const browser = await chromium.launch({channel:process.env.PRESSPROUT_BROWSER_CHANNEL ?? "chrome"});
  try {
    const page = await browser.newPage({locale:"en-US", viewport:{width:1440, height:1000}, timezoneId:"Europe/Warsaw"});
    page.setDefaultTimeout(5000);
    page.on("pageerror", error => errors.push(error.message));
    await page.route(origin + "/**", libraryRoutes(desk, state));
    const library = page.locator(".ps-article-library");
    const table = library.getByRole("table", {name:"Articles", exact:true});
    const row = title => table.getByRole("row").filter({has:page.getByRole("link", {name:title, exact:true})});
    const writes = () => state.requests.filter(line => !line.startsWith("GET "));
    const quick = title => row(title).getByRole("button", {name:`Quick edit “${title}”`, exact:true});
    const form = page.getByRole("form", {name:/^Quick edit · /});
    const notice = text => library.getByRole("status").filter({hasText:text});

    await page.goto(origin + "/admin/");
    await row("Garden Zinnia").waitFor();

    // Escape closes quick edit and returns focus to the title.
    await quick("Garden Aster").click();
    assert.equal(await page.evaluate(() => document.activeElement?.getAttribute("lang")), "uk", "the title field takes focus");
    await page.keyboard.press("Escape");
    await row("Garden Aster").waitFor();
    assert.equal(await page.evaluate(() => document.activeElement?.textContent), "Garden Aster");
    assert.equal(writes().length, 0);

    // A draft gets a new title and slug and is published where the Publish box suggests: at /slug in
    // the site's default language.
    await quick("Garden Zinnia").click();
    assert.equal(await form.getByRole("combobox", {name:"Status", exact:true}).inputValue(), "draft");
    await form.getByRole("textbox", {name:"Title", exact:true}).fill("Zinnias for cutting");
    await form.getByRole("textbox", {name:"Slug", exact:true}).fill("zinnias");
    await form.getByRole("combobox", {name:"Status", exact:true}).selectOption("published");
    assert.equal(await form.getByRole("checkbox").count(), 0, "a first publication needs no choice about the draft");
    await form.getByRole("button", {name:"Update", exact:true}).click();
    await notice("“Zinnias for cutting” updated.").waitFor();
    assert.deepEqual(writes(), [`PUT /api/v1/content/${id(20)}`, `POST /api/v1/content/${id(20)}/publication`]);
    assert.deepEqual(state.publications.at(-1), {id:id(20), revision:2, path:"/zinnias", visibility:"public"});
    await row("Zinnias for cutting").getByRole("link", {name:"View “Zinnias for cutting” on the site"}).waitFor();
    assert.equal(await page.evaluate(() => document.activeElement?.textContent), "Zinnias for cutting");

    // A live article publishes its updated draft at its own path unless the reader opts out.
    await quick("Garden Aster").click();
    await form.getByRole("textbox", {name:"Title", exact:true}).fill("Asters");
    const publishDraft = form.getByRole("checkbox", {name:"Publish the updated draft", exact:true});
    assert.equal(await publishDraft.isChecked(), true);
    await form.getByRole("button", {name:"Update", exact:true}).click();
    await notice("“Asters” updated.").waitFor();
    assert.deepEqual(state.publications.at(-1), {id:id(21), revision:2, path:"/uk/entry-21", visibility:"public"});

    // Scheduling checks the local time first, then sends the instant and the browser's zone.
    await quick("Cover crops").click();
    await form.getByRole("combobox", {name:"Status", exact:true}).selectOption("scheduled");
    await form.getByLabel("Publish on", {exact:true}).fill("2020-01-01T09:00");
    await form.getByRole("button", {name:"Update", exact:true}).click();
    await form.getByRole("alert").filter({hasText:"Choose a valid future time in your local time zone."}).waitFor();
    await form.getByLabel("Publish on", {exact:true}).fill("2030-03-01T09:00");
    await form.getByRole("button", {name:"Update", exact:true}).click();
    await notice("“Cover crops” updated.").waitFor();
    const schedule = state.schedules.at(-1);
    assert.deepEqual({...schedule}, {id:id(22), action:"publish", due_at:"2030-03-01T08:00:00.000Z", timezone:"Europe/Warsaw",
      expected_generation:0, revision:1, path:"/entry-22", visibility:"public"});
    await row("Cover crops").locator(".ps-row-state").filter({hasText:"— Scheduled"}).waitFor();

    // Pending releases are edited in the full editor, even by publishers.
    await quick("Cover crops").click();
    await form.getByText("Manage the pending schedule in Edit.").waitFor();
    assert.equal(await form.getByRole("combobox").count(), 0);
    await page.keyboard.press("Escape");

    // A conflict keeps quick edit open with the reader's changes.
    await quick("Old notice").click();
    await form.getByRole("textbox", {name:"Title", exact:true}).fill("Older notice");
    state.articles.find(item => item.content_id === id(24)).version = 9;
    await form.getByRole("button", {name:"Update", exact:true}).click();
    await form.getByRole("alert").filter({hasText:"The article changed. Reload the list and try again."}).waitFor();
    assert.equal(await form.getByRole("textbox", {name:"Title", exact:true}).inputValue(), "Older notice");
    await form.getByRole("button", {name:"Cancel", exact:true}).click();
    await page.reload();
    await row("Old notice").waitFor();

    // Bulk edit: the selection can shrink before the status applies to each article.
    await row("About studio").getByRole("checkbox").check();
    await row("Asters").getByRole("checkbox").check();
    await library.getByText("2 selected", {exact:true}).waitFor();
    await library.getByRole("combobox", {name:"Bulk actions", exact:true}).selectOption("edit");
    await library.getByRole("button", {name:"Apply", exact:true}).first().click();
    const bulk = page.getByRole("form", {name:"Bulk edit"});
    await bulk.getByRole("button", {name:"Remove “Asters” from the selection", exact:true}).click();
    assert.deepEqual(await bulk.getByRole("list", {name:"Selected articles"}).getByRole("listitem").allInnerTexts(), ["About studio"]);
    await bulk.getByRole("combobox", {name:"Status", exact:true}).selectOption("draft");
    const before = writes().length;
    await bulk.getByRole("button", {name:"Update", exact:true}).click();
    await notice("“About studio” updated.").waitFor();
    assert.deepEqual(writes().slice(before), [`DELETE /api/v1/content/${id(23)}/publication`]);
    // The notice comes before the list reloads, so wait for the row to show its new state.
    await row("About studio").locator(".rc-column-title").filter({hasText:"— Draft"}).waitFor();

    // A first publication in bulk uses the address each article's type suggests, and says so.
    await row("Garden tours").getByRole("checkbox").check();
    await library.getByRole("combobox", {name:"Bulk actions", exact:true}).selectOption("edit");
    await library.getByRole("button", {name:"Apply", exact:true}).first().click();
    await bulk.getByText("at /{locale}/about/{slug} the first time").waitFor();
    await bulk.getByRole("combobox", {name:"Status", exact:true}).selectOption("published");
    await bulk.getByRole("button", {name:"Update", exact:true}).click();
    await notice("“Garden tours” updated.").waitFor();
    assert.deepEqual(state.publications.at(-1), {id:id(25), revision:1, path:"/about/entry-25", visibility:"public"});

    await row("Cover crops").getByRole("checkbox").check();
    await row("Garden tours").getByRole("checkbox").check();
    await library.getByRole("combobox", {name:"Bulk actions", exact:true}).selectOption("edit");
    await library.getByRole("button", {name:"Apply", exact:true}).first().click();
    await bulk.getByRole("combobox", {name:"Status", exact:true}).selectOption("private");
    await bulk.getByRole("listitem").filter({hasText:"Cover crops"}).getByText(/Skipped/).waitFor();
    await bulk.getByRole("button", {name:"Update", exact:true}).click();
    await library.getByRole("alert").filter({hasText:/Cover crops.*Skipped/}).waitFor();
    await row("Garden tours").locator(".rc-column-title").filter({hasText:"Private"}).waitFor();
    assert.equal(state.schedules.length, 1);

    // Bulk Trash asks before withdrawing live articles; the notice restores them as drafts.
    await row("Asters").getByRole("checkbox").check();
    await row("Old notice").getByRole("checkbox").check();
    await library.getByRole("combobox", {name:"Bulk actions", exact:true}).selectOption("trash");
    page.once("dialog", dialog => void dialog.dismiss());
    await library.getByRole("button", {name:"Apply", exact:true}).first().click();
    assert.equal(writes().filter(line => line.endsWith("/trash")).length, 0, "dismissing the question keeps the articles");
    await library.getByRole("combobox", {name:"Bulk actions", exact:true}).selectOption("trash");
    page.once("dialog", dialog => void dialog.accept());
    await library.getByRole("button", {name:"Apply", exact:true}).first().click();
    await notice("2 articles moved to Trash.").waitFor();
    await row("Old notice").waitFor({state:"detached"});
    assert.deepEqual(writes().filter(line => line.startsWith("PUT") && line.endsWith("/trash")),
      [`PUT /api/v1/content/${id(21)}/trash`, `PUT /api/v1/content/${id(24)}/trash`]);
    await library.getByRole("link", {name:"Trash (2)"}).waitFor();
    await library.getByRole("button", {name:"Restore as drafts", exact:true}).click();
    await notice("2 articles restored as unpublished drafts.").waitFor();
    await row("Old notice").waitFor();

    // The Trash screen restores one article and opens it.
    await row("Old notice").getByRole("button", {name:"Move “Old notice” to Trash", exact:true}).click();
    await notice("Article moved to Trash.").waitFor();
    await page.goto(origin + "/admin/trash?type=page");
    await page.getByRole("table", {name:"Trash", exact:true}).getByText("No matching articles in Trash.").waitFor();
    await page.getByRole("link", {name:"Clear filters", exact:true}).click();
    const trash = page.getByRole("table", {name:"Trash", exact:true});
    await trash.getByRole("row").filter({hasText:"Old notice"}).waitFor();
    assert.equal(await page.getByRole("searchbox").count(), 0, "Trash has no search");
    assert.equal(await trash.getByRole("link", {name:"Old notice"}).count(), 0, "trashed titles are not links");
    await page.getByRole("button", {name:"Restore Old notice as draft", exact:true}).click();
    await page.getByRole("status").filter({hasText:"Article restored as an unpublished draft."}).waitFor();
    await trash.getByText("Trash is empty.", {exact:true}).waitFor();
    await page.getByRole("button", {name:"Open restored draft", exact:true}).click();
    await page.getByRole("textbox", {name:"Title", exact:true}).waitFor();
    assert.equal(new URL(page.url()).pathname, `/admin/articles/${id(24)}`);

    // A refused second step still saves the draft. The next edit uses its new version.
    await page.goto(origin + "/admin/");
    await quick("Old notice").click();
    await form.getByRole("textbox", {name:"Title", exact:true}).fill("New notice");
    await form.getByRole("combobox", {name:"Status", exact:true}).selectOption("published");
    await page.route(origin + "/api/v1/content/" + id(24) + "/publication",
      route => route.fulfill({status:403, json:{title:"Publish refused"}}), {times:1});
    await form.getByRole("button", {name:"Update", exact:true}).click();
    await library.getByRole("alert").filter({hasText:"Draft revision 2 saved."}).waitFor();
    await quick("New notice").click();
    await form.getByRole("textbox", {name:"Title", exact:true}).fill("Updated notice");
    await form.getByRole("button", {name:"Update", exact:true}).click();
    await notice("“Updated notice” updated.").waitFor();

    state.session = librarySession({role:"contributor", capabilities:["content"]});
    await page.goto(origin + "/admin/");
    await quick("Cover crops").click();
    await form.getByRole("textbox", {name:"Title", exact:true}).fill("Winter cover crops");
    const start = state.requests.length;
    await form.getByRole("button", {name:"Update", exact:true}).click();
    await notice("“Winter cover crops” updated.").waitFor();
    assert.equal(state.requests.slice(start).some(line => line.includes("/schedule")), false);

    // On a phone the edit row spans the screen and its fields stack.
    await page.setViewportSize({width:390, height:844});
    await page.goto(origin + "/admin/");
    await row("Winter cover crops").waitFor();
    await row("Winter cover crops").getByRole("button", {name:"Show more details"}).click();
    await quick("Winter cover crops").click();
    const title = await form.getByRole("textbox", {name:"Title", exact:true}).boundingBox();
    const slug = await form.getByRole("textbox", {name:"Slug", exact:true}).boundingBox();
    assert.ok(title.width > 250 && slug.y > title.y, "fields stack at phone width");
    assert.equal(await page.evaluate(() => document.documentElement.scrollWidth > innerWidth), false);
    assert.deepEqual(errors, []);
  } finally {
    await browser.close();
  }
});

test("bulk tags update selected drafts and report stale rows", {timeout:90_000}, async () => {
  const desk = await buildDesk();
  const origin = "http://tags.localhost";
  const live = {...article(1, "Story", {state:"published", categories:[id(81)]}), garden_id:id(92)};
  const stale = {...article(2, "Stale"), garden_id:id(92)};
  const other = article(3, "Other");
  const state = {requests:[], session:librarySession(), articles:[live, stale, other]};
  const browser = await chromium.launch({channel:process.env.PRESSPROUT_BROWSER_CHANNEL ?? "chrome"});
  try {
    const page = await browser.newPage({locale:"en-US"});
    page.setDefaultTimeout(5000);
    await page.route(origin + "/**", libraryRoutes(desk, state));
    // The tags of the articles' garden, not those of the main one.
    await page.route(origin + "/api/v1/taxonomy/terms?*", route => route.fulfill({json:{items:[
      new URL(route.request().url()).searchParams.get("garden_id") === id(92) ? {kind:"tag", term_id:id(88), label:"Campaign"}
        : {kind:"tag", term_id:id(89), label:"Main campaign"}]}}));
    await page.goto(origin + "/admin/");
    const library = page.locator(".ps-article-library");
    const select = title => library.getByRole("row").filter({has:page.getByRole("link", {name:title, exact:true})}).getByRole("checkbox").check();
    const apply = async action => {
      await library.getByRole("combobox", {name:"Bulk actions", exact:true}).selectOption(action);
      await library.getByRole("button", {name:"Apply", exact:true}).first().click();
      await library.getByText("Choose tag", {exact:true}).click();
      await library.getByRole("checkbox", {name:"Campaign"}).check();
      await library.getByRole("button", {name:"Update", exact:true}).click();
    };
    await select("Story");
    await select("Stale");
    stale.version++;
    await apply("add-tag");
    await library.getByRole("alert").filter({hasText:/Stale.*The article changed/}).waitFor();
    assert.deepEqual(live.term_ids, [id(81), id(88)]);
    assert.deepEqual(stale.term_ids, []);
    await page.reload();
    await select("Story");
    await apply("remove-tag");
    await library.getByText("“Story” updated.", {exact:true}).waitFor();
    assert.deepEqual(live.term_ids, [id(81)]);
    assert.equal(live.draft_revision, 3);
    assert.equal(live.published_revision, 1);
    assert.equal(other.version, 1);
    assert.deepEqual(state.requests.filter(line => !line.startsWith("GET ")), Array(2).fill(`PUT /api/v1/content/${id(1)}`));
  } finally { await browser.close(); }
});

test("a move into a garden can leave out the start of the address", {timeout:90_000}, async () => {
  const desk = await buildDesk();
  const origin = "http://move.localhost";
  const garden = (number, key, main) => ({garden_id:id(number), key, name:main ? "Main garden" : "Products", main, address:key, full_address:main ? "/" : `/${key}`, segments_before_language:0,
    state:"open", effective_state:"open", all_types:true, manages_terms:true, languages:{default:"en", locales:["en"]}});
  const pump = {...article(1, "Pump", {state:"published"}), garden_id:id(91), translation_group_id:id(95)};
  const state = {requests:[], session:{...librarySession(), gardens:[garden(91, "", true), garden(92, "products-move", false)]}, articles:[pump]};
  const previews = [], moves = [];
  const browser = await chromium.launch({channel:process.env.PRESSPROUT_BROWSER_CHANNEL ?? "chrome"});
  try {
    const page = await browser.newPage({locale:"en-US"});
    page.setDefaultTimeout(5000);
    await page.route(origin + "/**", libraryRoutes(desk, state));
    await page.route(origin + `/api/v1/gardens/${id(92)}/move**`, route => {
      const body = route.request().postDataJSON();
      if (!route.request().url().endsWith("/preview")) {
        moves.push(body);
        return route.fulfill({json:{target_garden_id:id(92), moved_groups:1, moved_items:1}});
      }
      previews.push(body.remove_path_prefix ?? "");
      return route.fulfill({json:{can_move:true, moved_groups:1, published_count:1, detached_from_tree:0, attached_to_tree:0, blockers:[],
        items:[{content_id:pump.content_id, locale:"en", title:"Pump", published:true, current_path:"/products/pump", target_path:body.remove_path_prefix ? "/pump" : "/products/pump"}]}});
    });
    await page.goto(origin + "/admin/");
    const library = page.locator(".ps-article-library");
    await library.getByRole("row").filter({hasText:"Pump"}).getByRole("checkbox").check();
    await library.getByRole("combobox", {name:"Bulk actions", exact:true}).selectOption("move-garden");
    await library.getByRole("button", {name:"Apply", exact:true}).first().click();
    const prefix = page.getByLabel("Leave out this start of the address", {exact:true});
    await page.getByText("New address").waitFor();
    await prefix.fill(" products/ ");
    assert.deepEqual([...new Set(previews)], [""]);
    await prefix.blur();
    await page.getByText("/pump", {exact:true}).waitFor();
    assert.equal(previews.at(-1), "/products");
    await page.getByRole("button", {name:"Move now", exact:true}).click();
    await page.getByText(/^Moved 1 article group/).waitFor();
    assert.deepEqual(moves.map(body => [body.translation_group_ids, body.remove_path_prefix]), [[[id(95)], "/products"]]);
  } finally { await browser.close(); }
});

test("bulk Draft checks the listed schedules and mixed restore keeps failures after dismissal", {timeout:90_000}, async () => {
  const desk = await buildDesk();
  const origin = "http://draft.localhost";
  const added = article(1, "New launch");
  const replaced = article(2, "Moved launch", {state:"scheduled"});
  const stale = {...article(3, "Old notice"), trashed:true};
  const state = {requests:[], session:librarySession(), articles:[added, replaced, stale, {...article(4, "Old story"), trashed:true}]};
  const browser = await chromium.launch({channel:process.env.PRESSPROUT_BROWSER_CHANNEL ?? "chrome"});
  try {
    const page = await browser.newPage({locale:"en-US"});
    page.setDefaultTimeout(5000);
    await page.route(origin + "/**", libraryRoutes(desk, state));
    const list = page.locator(".ps-content-list");
    const select = title => list.getByRole("row").filter({hasText:title}).getByRole("checkbox").check();
    const apply = async action => {
      await list.getByRole("combobox", {name:"Bulk actions", exact:true}).selectOption(action);
      await list.getByRole("button", {name:"Apply", exact:true}).first().click();
    };
    const draft = async () => {
      await apply("edit");
      const bulk = page.getByRole("form", {name:"Bulk edit"});
      await bulk.getByRole("combobox", {name:"Status", exact:true}).selectOption("draft");
      await bulk.getByRole("button", {name:"Update", exact:true}).click();
    };
    await page.goto(origin + "/admin/");
    await select(added.title);
    await select(replaced.title);
    // A colleague schedules both unchanged revisions after the list loads.
    Object.assign(added, {scheduled_at:replaced.scheduled_at, schedule_action:"publish", schedule_generation:1});
    replaced.schedule_generation++;
    await draft();
    const failures = list.getByRole("alert");
    await failures.filter({hasText:added.title}).filter({hasText:replaced.title}).waitFor();
    assert.equal(await failures.getByText(/Reload the list/).count(), 2);
    assert.equal(await list.getByText(/articles? updated\./).count(), 0);
    assert.deepEqual([added.schedule_generation, replaced.schedule_generation], [1, 4]);
    await page.reload();
    await select(added.title);
    await select(replaced.title);
    await draft();
    await list.getByText("2 articles updated.").waitFor();
    assert.deepEqual([added.scheduled_at, replaced.scheduled_at], [undefined, undefined]);

    // Already-live articles with unpublished changes are reported as untouched by default, and published when opted in.
    const ahead1 = {...article(10, "Live draft one", {state:"published"}), draft_revision:2};
    const ahead2 = {...article(11, "Live draft two", {state:"published"}), draft_revision:3};
    state.articles.push(ahead1, ahead2);
    await page.reload();
    await select(ahead1.title);
    await select(ahead2.title);
    const pubBefore = (state.publications ?? []).length;
    await apply("edit");
    const bulk = page.getByRole("form", {name:"Bulk edit"});
    await bulk.getByRole("combobox", {name:"Status", exact:true}).selectOption("published");
    assert.equal(await bulk.getByRole("checkbox", {name:"Publish unpublished changes", exact:true}).isChecked(), false);
    await bulk.getByRole("button", {name:"Update", exact:true}).click();
    await list.getByText("2 articles were already live; their unpublished changes are still waiting.", {exact:true}).waitFor();
    assert.equal((state.publications ?? []).length, pubBefore, "default bulk Published must not publish waiting drafts");

    await select(ahead1.title);
    await select(ahead2.title);
    await apply("edit");
    await bulk.getByRole("combobox", {name:"Status", exact:true}).selectOption("published");
    await bulk.getByRole("checkbox", {name:"Publish unpublished changes", exact:true}).check();
    await bulk.getByRole("button", {name:"Update", exact:true}).click();
    await list.getByText("2 articles updated.", {exact:true}).waitFor();
    assert.deepEqual(state.publications.slice(pubBefore).map(entry => [entry.id, entry.revision]), [[ahead2.content_id, 3], [ahead1.content_id, 2]]);

    await page.goto(origin + "/admin/trash");
    await select(stale.title);
    await select("Old story");
    stale.version++;
    await apply("restore");
    const success = list.getByRole("status").filter({hasText:"Article restored as an unpublished draft."});
    await success.getByRole("button", {name:/Dismiss/}).click();
    await success.waitFor({state:"hidden"});
    await failures.filter({hasText:stale.title}).filter({hasText:"Reload the list and try again."}).waitFor();
  } finally { await browser.close(); }
});

test("offline articles keep their custom address in the list and Publish box and warn when taken", {timeout:90_000}, async () => {
  const desk = await buildDesk();
  const origin = "http://retained.localhost";
  const custom = article(40, "Custom route", {state:"published", path:"/blog/custom-x", day:12});
  const claimant = article(41, "Claimant", {state:"draft", day:13});
  const state = {requests:[], session:librarySession(), articles:[custom, claimant]};
  const errors = [];
  const browser = await chromium.launch({channel:process.env.PRESSPROUT_BROWSER_CHANNEL ?? "chrome"});
  try {
    const page = await browser.newPage({locale:"en-US", viewport:{width:1440, height:1000}});
    page.setDefaultTimeout(5000);
    page.on("pageerror", error => errors.push(error.message));
    await page.route(origin + "/**", libraryRoutes(desk, state));
    const list = page.locator(".ps-content-list");
    const select = title => list.getByRole("row").filter({hasText:title}).getByRole("checkbox").check();
    const bulkStatus = async value => {
      await list.getByRole("combobox", {name:"Bulk actions", exact:true}).selectOption("edit");
      await list.getByRole("button", {name:"Apply", exact:true}).first().click();
      const bulk = page.getByRole("form", {name:"Bulk edit"});
      await bulk.getByRole("combobox", {name:"Status", exact:true}).selectOption(value);
      await bulk.getByRole("button", {name:"Update", exact:true}).click();
    };

    // Going live -> Draft -> Published from the list preserves /blog/custom-x instead of resetting to /entry-40.
    await page.goto(origin + "/admin/");
    await select(custom.title);
    await bulkStatus("draft");
    await list.getByText("“Custom route” updated.").waitFor();
    await select(custom.title);
    await bulkStatus("published");
    await list.getByText("“Custom route” updated.").waitFor();
    assert.equal(state.publications.at(-1).path, "/blog/custom-x");

    // In the Publish box, the redirect sentence appears only when the path actually changes.
    await page.goto(`${origin}/admin/articles/${custom.content_id}`);
    const pathInput = page.locator(".ps-publish-path input");
    await pathInput.waitFor();
    assert.equal(await pathInput.inputValue(), "/blog/custom-x");
    assert.equal(await page.getByText("The current address will redirect (308) to the new path when you publish.").count(), 0);
    await pathInput.fill("/blog/renamed-x");
    await page.getByText("The current address will redirect (308) to the new path when you publish.").waitFor();
    await pathInput.fill("/blog/custom-x");
    assert.equal(await page.getByText("The current address will redirect (308) to the new path when you publish.").count(), 0);

    // After withdrawing, the Publish box keeps the previous address and warns when edited away from it.
    page.once("dialog", dialog => void dialog.accept());
    await page.getByRole("button", {name:"Withdraw", exact:true}).click();
    await page.getByText("Publication withdrawn.").waitFor();
    assert.equal(await pathInput.inputValue(), "/blog/custom-x");
    assert.equal(await page.getByText("The previous address will redirect (308) to the new path when you publish.").count(), 0);
    await pathInput.fill("/blog/other-x");
    await page.getByText("The previous address will redirect (308) to the new path when you publish.").waitFor();
    await page.getByRole("button", {name:"Use /blog/custom-x", exact:true}).click();
    assert.equal(await pathInput.inputValue(), "/blog/custom-x");

    // When another page claims /blog/custom-x while this article is offline, both the list and the Publish box say so.
    Object.assign(claimant, {published_revision:1, visibility:"public", path:"/blog/custom-x", published_at:"2026-11-28T10:00:00Z", generation:1});
    await page.goto(origin + "/admin/");
    await select(custom.title);
    await bulkStatus("published");
    await list.getByRole("alert").filter({hasText:"Its previous address /blog/custom-x is now used by another page. Open Edit to choose a new path."}).waitFor();

    await page.goto(`${origin}/admin/articles/${custom.content_id}`);
    await pathInput.waitFor();
    assert.equal(await pathInput.inputValue(), "");
    await page.getByText("Its previous address /blog/custom-x is now used by another page. Choose a new path.").waitFor();
    assert.deepEqual(errors, []);
  } finally { await browser.close(); }
});
