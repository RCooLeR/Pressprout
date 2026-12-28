import assert from "node:assert/strict";
import test from "node:test";
import {articles, openOverview, page as pageType} from "./overview-fixture.mjs";

test("overview widgets move, collapse and hide, and the layout stays in this browser", {timeout:90_000}, async () => {
  const fixture = await openOverview({viewport:{width:1440, height:1000}});
  const {page} = fixture;
  try {
    await page.goto("http://desk.localhost/admin/overview");
    await page.getByRole("heading", {name:"Overview", exact:true, level:1}).waitFor();
    await fixture.box("Site health").waitFor();
    assert.deepEqual(await fixture.columns(), [["At a glance", "Activity"], ["Quick draft", "Site health", "Analytics"]]);
    await fixture.box("Analytics").getByText("Views in the last 7 days").waitFor();

    // Down from the bottom of the first column moves to the top of the second; focus stays on the handle.
    await page.getByRole("button", {name:"Move Activity box down", exact:true}).click();
    assert.deepEqual(await fixture.columns(), [["At a glance"], ["Activity", "Quick draft", "Site health", "Analytics"]]);
    assert.equal(await page.evaluate(() => document.activeElement?.getAttribute("aria-label")), "Move Activity box down");
    await page.getByRole("button", {name:"Move Site health box up", exact:true}).click();
    assert.deepEqual(await fixture.columns(), [["At a glance"], ["Activity", "Site health", "Quick draft", "Analytics"]]);
    assert.equal(await page.getByRole("button", {name:"Move At a glance box up", exact:true}).isDisabled(), true);
    assert.equal(await page.getByRole("button", {name:"Move Analytics box down", exact:true}).isDisabled(), true);

    const glanceToggle = page.getByRole("button", {name:"Toggle panel: At a glance", exact:true});
    await glanceToggle.click();
    assert.equal(await glanceToggle.getAttribute("aria-expanded"), "false");
    assert.equal(await fixture.box("At a glance").locator(".rc-postbox-body").isHidden(), true);

    await page.getByRole("button", {name:"Screen options", exact:true}).click();
    const options = page.getByRole("group", {name:"Boxes", exact:true});
    assert.deepEqual(await options.getByRole("checkbox").evaluateAll(boxes => boxes.map(box => box.parentElement.textContent.trim())),
      ["Needs attention", "At a glance", "Activity", "Quick draft", "Site health", "Analytics"]);
    await options.getByRole("checkbox", {name:"Quick draft", exact:true}).uncheck();
    await options.getByRole("checkbox", {name:"Needs attention", exact:true}).uncheck();
    assert.equal(await fixture.box("Quick draft").count(), 0);
    assert.equal(await page.locator(".ps-overview-cards").count(), 0);

    await page.reload();
    await fixture.box("Site health").waitFor();
    assert.deepEqual(await fixture.columns(), [["At a glance"], ["Activity", "Site health", "Analytics"]]);
    assert.equal(await page.getByRole("button", {name:"Toggle panel: At a glance", exact:true}).getAttribute("aria-expanded"), "false");
    assert.equal(await page.locator(".ps-overview-cards").count(), 0);
    await page.getByRole("button", {name:"Screen options", exact:true}).click();
    await options.getByRole("checkbox", {name:"Quick draft", exact:true}).check();
    await options.getByRole("checkbox", {name:"Needs attention", exact:true}).check();
    // A shown box returns to its place, after Site health in the second column.
    assert.deepEqual(await fixture.columns(), [["At a glance"], ["Activity", "Site health", "Quick draft", "Analytics"]]);
    await page.locator(".ps-overview-cards").waitFor();
    assert.deepEqual(fixture.pageErrors, []);
  } finally {
    await fixture.browser.close();
  }
});

test("a failing endpoint shows an error in its own widget and Retry recovers it", {timeout:90_000}, async () => {
  const fixture = await openOverview();
  const {page, state} = fixture;
  try {
    state.failures["/api/v1/site/health"] = 503;
    state.failures["/api/v1/content/counts"] = 500;
    state.failedPublications = [{schedule_id:"s1", content_id:articles[1].content_id, title:"Fresh draft", locale:"en",
      due_at:"2026-09-20T08:00:00Z", state:"failed", action:"publish"}];
    await page.goto("http://desk.localhost/admin/overview");
    const health = fixture.box("Site health");
    const schema = health.locator('tr[data-check="schema"]');
    await schema.getByRole("alert").filter({hasText:"Could not load this check."}).waitFor();
    assert.match(await schema.getByRole("alert").textContent(), /Service unavailable for the test/);
    assert.equal(await health.locator('tr[data-check="database"]').getByRole("button", {name:"Retry"}).count(), 1);
    await health.locator('tr[data-check="backups"]').getByText("Good").waitFor();
    assert.match(await health.locator('tr[data-check="publications"]').textContent(), /Critical.*Failed in the last 30 days: 1/);
    await health.locator(".ps-health-summary").filter({hasText:"2 items need attention"}).waitFor();

    const glance = fixture.box("At a glance");
    await glance.getByText("Could not load the article counts.").waitFor();
    // Media, users and reviews keep loading on their own.
    await glance.getByText("8 media files").waitFor();
    await fixture.box("Activity").locator(".ps-activity-edits li").first().waitFor();
    assert.equal(await page.locator('.ps-overview-card[data-card="translations"]').count(), 0);
    const failedCard = page.locator('.ps-overview-card[data-card="failed"]');
    assert.equal(await failedCard.getAttribute("data-tone"), "critical");
    assert.match(await failedCard.textContent(), /Failed publications1Last 30 days · Open calendar/);

    state.overdue = "2026-11-27T20:00:00Z";
    delete state.failures["/api/v1/site/health"];
    delete state.failures["/api/v1/content/counts"];
    await schema.getByRole("button", {name:"Retry", exact:true}).click();
    await schema.getByText("Version 229, as this build requires").waitFor();
    await health.locator('tr[data-check="database"]').getByText("PostgreSQL 17.2").waitFor();
    const overdue = health.locator('tr[data-check="overdue"]');
    await overdue.getByText(/Still pending since/).waitFor();
    assert.equal(new URL(await overdue.getByRole("link").getAttribute("href"), "https://desk.localhost").searchParams.get("due"), state.overdue);
    await glance.getByRole("button", {name:"Retry", exact:true}).click();
    await glance.getByText("2 Post").waitFor();
    await page.locator('.ps-overview-card[data-card="translations"]').waitFor();
    assert.equal(fixture.requests.filter(item => item.path === "/api/v1/site/health").length, 2);
    assert.deepEqual(fixture.pageErrors, []);
  } finally {
    await fixture.browser.close();
  }
});

test("quick draft saves a draft of the chosen type and language", {timeout:90_000}, async () => {
  const fixture = await openOverview();
  const {page, state, requests} = fixture;
  try {
    await page.goto("http://desk.localhost/admin/overview");
    const draft = fixture.box("Quick draft");
    await draft.getByRole("link", {name:"Fresh draft", exact:true}).waitFor();
    assert.equal(requests.find(item => item.path === "/api/v1/content" && item.query.status === "drafts").query.author, "00000000-0000-4000-8000-000000000007");
    const save = draft.getByRole("button", {name:"Save draft", exact:true});
    assert.equal(await save.isDisabled(), true);
    await draft.getByLabel("Type", {exact:true}).selectOption({label:"Notice"});
    assert.equal(await draft.getByLabel("Content", {exact:true}).count(), 0);
    await draft.getByLabel("Type", {exact:true}).selectOption({label:"Page"});
    await draft.getByLabel("Language", {exact:true}).selectOption("uk");
    await draft.getByLabel("Title", {exact:true}).fill("Saving tomato seeds");
    await draft.getByLabel("Content", {exact:true}).fill("Pick the ripest fruit.\nScoop the seeds.\n\nLet them ferment for three days.");
    await page.getByRole("button", {name:"Move Quick draft box up", exact:true}).click();
    const options = page.getByRole("button", {name:"Screen options", exact:true});
    await options.click();
    const toggle = page.getByRole("checkbox", {name:"Quick draft", exact:true});
    await toggle.uncheck();
    await options.click();
    let prompt;
    page.once("dialog", async dialog => { prompt = dialog.type(); await dialog.dismiss(); });
    await fixture.main.getByRole("link", {name:"New article", exact:true}).first().click();
    assert.equal(prompt, "confirm");
    await options.click();
    await toggle.check();
    await options.click();
    // The saved payload below checks all fields after both remounts.
    const editsBefore = requests.filter(item => item.path === "/api/v1/content/recent-edits").length;
    const editsReloaded = page.waitForResponse(response => new URL(response.url()).pathname === "/api/v1/content/recent-edits");
    editsReloaded.catch(() => {});
    await save.click();
    await draft.getByRole("status").filter({hasText:"Draft saved."}).waitFor();
    assert.equal(await draft.getByRole("link", {name:"Edit “Saving tomato seeds”", exact:true}).getAttribute("href"),
      "/admin/articles/00000000-0000-4000-8000-000000000030");
    assert.equal(state.created.length, 1);
    const [body] = state.created;
    assert.deepEqual({type:body.type_id, locale:body.locale, title:body.title, slug:body.slug, values:body.values, format:body.body.format},
      {type:pageType.type_id, locale:"uk", title:"Saving tomato seeds", slug:"", values:[], format:"pressprout.blocks"});
    assert.deepEqual(body.body.blocks.map(block => [block.type, block.attrs.text]),
      [["core.paragraph", "Pick the ripest fruit. Scoop the seeds."], ["core.paragraph", "Let them ferment for three days."]]);
    assert.equal(await draft.getByLabel("Title", {exact:true}).inputValue(), "");
    // The lists that show the new draft read again.
    await editsReloaded;
    assert.ok(requests.filter(item => item.path === "/api/v1/content/recent-edits").length > editsBefore);

    state.failures["/api/v1/content"] = 422;
    await draft.getByLabel("Title", {exact:true}).fill("Needs fields");
    await save.click();
    await draft.getByRole("alert").filter({hasText:"The draft was not saved."}).waitFor();
    assert.equal(await draft.getByLabel("Title", {exact:true}).inputValue(), "Needs fields");
    assert.equal(await draft.getByRole("link", {name:"Open the full editor", exact:true}).getAttribute("href"), "/admin/articles/new?type=page");
    assert.deepEqual(fixture.pageErrors, []);
  } finally {
    await fixture.browser.close();
  }
});

test("the overview fits a phone and a folded menu in both themes", {timeout:90_000}, async () => {
  const fixture = await openOverview({viewport:{width:390, height:844}});
  const {page} = fixture;
  try {
    await page.goto("http://desk.localhost/admin/overview");
    await fixture.box("Site health").locator(".ps-health-summary").filter({hasText:"need"}).waitFor();
    for (const [width, theme] of [[390, "light"], [390, "dark"], [880, "light"], [880, "dark"], [1440, "light"], [1440, "dark"]]) {
      await page.setViewportSize({width, height:900});
      await page.evaluate(value => { document.documentElement.dataset.theme = value; }, theme);
      await page.evaluate(() => new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve))));
      const overflow = await page.evaluate(() => document.documentElement.scrollWidth - innerWidth);
      assert.ok(overflow <= 1, `the overview overflows by ${overflow}px at ${width}px`);
      const tops = await page.locator(".ps-postbox-column").evaluateAll(columns => columns.map(column => column.getBoundingClientRect().top));
      const lefts = await page.locator(".ps-postbox-column").evaluateAll(columns => columns.map(column => column.getBoundingClientRect().left));
      if (width < 1000) assert.ok(tops[1] > tops[0], `columns stack at ${width}px`);
      else assert.ok(lefts[1] > lefts[0] && Math.abs(tops[1] - tops[0]) < 2, `columns sit side by side at ${width}px`);
      if (process.env.PRESSPROUT_OVERVIEW_SHOTS) await page.screenshot({path:`${process.env.PRESSPROUT_OVERVIEW_SHOTS}/overview-${width}-${theme}.png`, fullPage:true});
    }
    assert.deepEqual(fixture.pageErrors, []);
  } finally {
    await fixture.browser.close();
  }
});

test("the analytics box shows the week, its top articles and a link to all statistics", {timeout:90_000}, async () => {
  const fixture = await openOverview();
  const {page, state} = fixture;
  try {
    await page.goto("http://desk.localhost/admin/overview");
    const box = fixture.box("Analytics");
    await box.getByText("Views in the last 7 days").waitFor();
    assert.match(await box.locator(".ps-analytics-total").textContent(), /120.*Views in the last 7 days.*Up 20% from the previous 7 days/);
    assert.equal(await box.locator(".ps-analytics-bar").count(), 7);
    const rows = await box.locator("table tbody tr").evaluateAll(items => items.map(item => item.textContent));
    assert.equal(rows.length, 7);
    assert.match(rows[0], /Fri, Sep 25.*10/);
    assert.match(await box.locator(".ps-analytics-facts").textContent(), /Listing views30Entrances45/);
    assert.equal(await box.getByRole("link", {name:"Live with edits", exact:true}).getAttribute("href"), "/admin/analytics/articles/00000000-0000-4000-8000-000000000001");
    assert.equal(await box.getByRole("link", {name:"View all statistics", exact:true}).getAttribute("href"), "/admin/analytics");

    // No views: no numbers; a zero previous week has no percentage.
    state.analytics = {...state.analytics, views:0, previous_views:0, listing_views:0, entrances:0, top_articles:[],
      days:state.analytics.days.map(({date}) => ({date, views:0}))};
    await page.reload();
    await box.getByText("No views in the last 7 days.").waitFor();
    assert.equal(await box.locator(".ps-analytics-total").count(), 0);
    assert.equal(await box.getByRole("link", {name:"View all statistics", exact:true}).count(), 1);

    state.analytics = {...state.analytics, views:5, days:state.analytics.days.map(({date}, index) => ({date, views:index === 6 ? 5 : 0}))};
    await page.reload();
    await box.getByText("No views in the previous 7 days.").waitFor();
    assert.deepEqual(fixture.pageErrors, []);
  } finally {
    await fixture.browser.close();
  }
});

test("a failing statistics request shows Retry while the other boxes load", {timeout:90_000}, async () => {
  const fixture = await openOverview();
  const {page, state} = fixture;
  try {
    state.failures["/api/v1/analytics/summary"] = 503;
    await page.goto("http://desk.localhost/admin/overview");
    const box = fixture.box("Analytics");
    await box.getByRole("alert").filter({hasText:"Could not load the statistics."}).waitFor();
    await fixture.box("Site health").locator(".ps-health-summary").filter({hasText:"need"}).waitFor();
    await fixture.box("At a glance").getByText("2 Post").waitFor();
    delete state.failures["/api/v1/analytics/summary"];
    await box.getByRole("button", {name:"Retry", exact:true}).click();
    await box.getByText("Views in the last 7 days").waitFor();
    assert.deepEqual(fixture.pageErrors, []);
  } finally {
    await fixture.browser.close();
  }
});

test("editors see the analytics box only with the analytics capability", {timeout:90_000}, async () => {
  const fixture = await openOverview();
  const {page, state, requests} = fixture;
  try {
    state.operate = false;
    await page.goto("http://desk.localhost/admin/overview");
    await fixture.box("At a glance").getByText("2 Post").waitFor();
    assert.equal(await fixture.box("Analytics").count(), 0);
    assert.equal(requests.some(item => item.path.startsWith("/api/v1/analytics")), false);
    await page.getByRole("button", {name:"Screen options", exact:true}).click();
    assert.deepEqual(await page.getByRole("group", {name:"Boxes", exact:true}).getByRole("checkbox")
      .evaluateAll(boxes => boxes.map(box => box.parentElement.textContent.trim())), ["Needs attention", "At a glance", "Activity", "Quick draft"]);

    state.editorAnalytics = true;
    await page.reload();
    await fixture.box("Analytics").getByText("Views in the last 7 days").waitFor();
    assert.deepEqual(await fixture.columns(), [["At a glance", "Activity"], ["Quick draft", "Analytics"]]);
    assert.deepEqual(fixture.pageErrors, []);
  } finally {
    await fixture.browser.close();
  }
});

test("quick draft uses configured languages without content and respects grants", {timeout:90_000}, async () => {
  const fixture = await openOverview({viewport:{width:1440, height:1000}});
  const {page, state} = fixture;
  try {
    state.contentLocales = [];
    state.languages = {default:"uk", locales:["uk"]};
    const draft = fixture.box("Quick draft");
    const language = draft.getByLabel("Language", {exact:true});
    const save = async locale => {
      await draft.getByLabel("Title", {exact:true}).fill("Seeds");
      await draft.getByRole("button", {name:"Save draft", exact:true}).click();
      await draft.getByRole("status").filter({hasText:"Draft saved."}).waitFor();
      assert.equal(state.created.at(-1).locale, locale);
    };
    await page.goto("http://desk.localhost/admin/overview");
    await save("uk");
    state.languages.locales.unshift("pl");
    await page.reload();
    assert.equal(await language.inputValue(), "uk");
    await language.selectOption("pl");
    await save("pl");
    // The languages come with the session, so an account without the settings right has them too.
    state.operate = false;
    await page.reload();
    await language.selectOption("pl");
    await save("pl");
    assert.equal(fixture.requests.some(request => request.path === "/api/v1/site/reading"), false);
    state.locale = "uk";
    await page.reload();
    await save("uk");
    assert.equal(await language.count(), 0);
    assert.deepEqual(fixture.pageErrors, []);
  } finally {
    await fixture.browser.close();
  }
});

test("quick draft asks for the garden when the account has several", {timeout:90_000}, async () => {
  const fixture = await openOverview({viewport:{width:1440, height:1000}});
  const {page, state} = fixture;
  try {
    const garden = (garden_id, name, locales) => ({garden_id, key:name.toLowerCase(), name, main:garden_id === "g-main", address:"", full_address:"/", segments_before_language:0,
      state:"active", effective_state:"active", all_types:true, languages:{default:locales[0], locales}});
    state.gardens = [garden("g-main", "Main", ["en"]), garden("g-orchard", "Orchard", ["en", "fr"]), garden("g-greenhouse", "Greenhouse", ["ko"])];
    state.grants = [{role:"editor", all_gardens:false, gardens:["g-orchard", "g-greenhouse"], all_locales:true}];
    await page.goto("http://desk.localhost/admin/overview");
    const draft = fixture.box("Quick draft");
    const field = draft.getByLabel("Garden", {exact:true});
    await field.waitFor();
    assert.deepEqual(await field.locator("option").allTextContents(), ["Choose a garden", "Orchard", "Greenhouse"]);
    await draft.getByLabel("Title", {exact:true}).fill("Seeds");
    await draft.getByRole("button", {name:"Save draft", exact:true}).click();
    assert.equal(await field.evaluate(element => element.validity.valueMissing), true);
    assert.deepEqual(state.created, []);
    await field.selectOption({label:"Orchard"});
    await draft.getByLabel("Language", {exact:true}).selectOption("fr");
    // Another garden without that language falls back to its own.
    await field.selectOption({label:"Greenhouse"});
    await draft.getByRole("button", {name:"Save draft", exact:true}).click();
    await draft.getByRole("status").filter({hasText:"Draft saved."}).waitFor();
    assert.deepEqual(state.created.map(({garden_id, locale}) => [garden_id, locale]), [["g-greenhouse", "ko"]]);
    // With one garden there is nothing to ask.
    state.grants[0].gardens = ["g-orchard"];
    await page.reload();
    await draft.getByLabel("Title", {exact:true}).fill("Apples");
    assert.equal(await field.count(), 0);
    assert.equal(await page.getByLabel("Switch garden", {exact:true}).count(), 0);
    await draft.getByRole("button", {name:"Save draft", exact:true}).click();
    await draft.getByRole("status").filter({hasText:"Draft saved."}).waitFor();
    assert.deepEqual([state.created.at(-1).garden_id, state.created.at(-1).locale], ["g-orchard", "en"]);
    assert.deepEqual(fixture.pageErrors, []);
  } finally {await fixture.browser.close();}
});

test("quick jump contains focus, follows selection and excludes stale hits", {timeout:90_000}, async () => {
  const fixture = await openOverview({viewport:{width:1280, height:600}});
  const {page} = fixture;
  let release;
  const delayed = new Promise(resolve => { release = resolve; });
  try {
    await page.route("**/content?q=zzsecond*", async route => {
      await delayed;
      await route.fulfill({json:{items:[]}});
    });
    await page.goto("http://desk.localhost/admin/overview");
    const trigger = page.getByRole("button", {name:"Quick jump", exact:true});
    await trigger.click();
    const dialog = page.getByRole("dialog", {name:"Quick jump"});
    const input = dialog.getByRole("combobox");
    const close = dialog.getByRole("button", {name:"Close menu"});
    const focused = locator => locator.evaluate(element => document.activeElement === element);
    assert.ok(await focused(input));
    await page.keyboard.press("Shift+Tab");
    assert.ok(await focused(close));
    await page.keyboard.press("Tab");
    assert.ok(await focused(input));
    await page.keyboard.press("ArrowUp");
    const selected = dialog.getByRole("option", {selected:true});
    assert.equal(await selected.getAttribute("id"), await input.getAttribute("aria-activedescendant"));
    assert.ok(await selected.evaluate(option => {
      const list = option.closest('[role="listbox"]');
      return list.scrollTop > 0 && option.getBoundingClientRect().bottom <= list.getBoundingClientRect().bottom + 1;
    }));
    await input.fill("zzfirst");
    await selected.waitFor();
    const pending = page.waitForRequest("**/content?q=zzsecond*");
    await input.fill("zzsecond");
    await page.keyboard.press("Enter");
    await pending;
    assert.equal(await dialog.getByRole("option").count(), 0);
    await page.keyboard.press("Enter");
    release();
    await dialog.getByText("No matching screens or articles.").waitFor();
    await page.keyboard.press("Tab");
    assert.ok(await focused(close));
    await page.keyboard.press("Escape");
    await dialog.waitFor({state:"hidden"});
    assert.ok(await focused(trigger));
    assert.equal(new URL(page.url()).pathname, "/admin/overview");
    assert.deepEqual(fixture.pageErrors, []);
  } finally {
    release();
    await fixture.browser.close();
  }
});

test("quick jump reports rejected, failed and empty article searches and offers continuation", async () => {
  const {page, browser, pageErrors} = await openOverview();
  let failed = false;
  try {
    await page.route("**/content?q=**", route => {
      const query = new URL(route.request().url()).searchParams.get("q");
      if (query.startsWith("one ")) return route.fulfill({status:422, json:{title:"Invalid"}});
      if (query === "zzretry" && !failed) { failed = true; return route.abort(); }
      const items = Array.from({length:8}, (_, index) => ({...articles[0], content_id:String(index), title:"Result "+index}));
      return route.fulfill({json:{items:query === "zzretry" ? [] : items, next:query === "zzmany" ? "more" : undefined}});
    });
    await page.goto("http://desk.localhost/admin/overview");
    await page.getByRole("button", {name:"Quick jump", exact:true}).click();
    const dialog = page.getByRole("dialog", {name:"Quick jump"});
    const input = dialog.getByRole("combobox");
    const empty = dialog.getByText("No matching screens or articles.");
    await input.fill("one two three four five six seven eight nine");
    await dialog.getByText("Searching articles…").waitFor();
    await dialog.getByText(/eight distinct words and 256 bytes/).waitFor();
    assert.equal(await empty.count(), 0);
    await input.fill("zzretry");
    await dialog.getByText("Could not search articles.").waitFor();
    assert.equal(await empty.count(), 0);
    await dialog.getByRole("button", {name:"Retry article search"}).click();
    await empty.waitFor();
    await input.fill("zzeight");
    await dialog.getByText("Result 7").waitFor();
    const more = dialog.getByRole("option", {name:/View all matching articles/});
    assert.equal(await more.count(), 0);
    await input.fill("zzmany");
    await more.click();
    await page.waitForURL("**/articles?s=zzmany");
    await page.reload();
    assert.equal(await page.getByLabel("Search articles", {exact:true}).inputValue(), "zzmany");
    assert.deepEqual(pageErrors, []);
  } finally { await browser.close(); }
});

test("quick jump keeps the selected screen when delayed articles arrive", async () => {
  const {page, browser} = await openOverview();
  let release;
  const held = new Promise(resolve => {release = resolve;});
  try {
    await page.route("**/content?q=articles*", async route => {
      await held;
      await route.fulfill({json:{items:[{...articles[0], title:"Late article"}]}});
    });
    await page.goto("http://desk.localhost/admin/overview");
    await page.getByRole("button", {name:"Quick jump", exact:true}).click();
    const dialog = page.getByRole("dialog", {name:"Quick jump"});
    const input = dialog.getByRole("combobox");
    await input.fill("articles");
    await input.press("ArrowDown");
    const selected = dialog.getByRole("option", {selected:true});
    const key = await selected.getAttribute("id");
    const label = await selected.locator(".ps-palette-option-label").textContent();
    release();
    await dialog.getByText("Late article").waitFor();
    assert.equal(await input.getAttribute("aria-activedescendant"), key);
    assert.equal(await selected.locator(".ps-palette-option-label").textContent(), label);
    await input.press("Enter");
    const destination = await page.getByRole("navigation").getByRole("link", {name:label, exact:true}).first().getAttribute("href");
    await page.waitForURL(new URL(destination, page.url()).href);
  } finally { release(); await browser.close(); }
});
