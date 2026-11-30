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

    delete state.failures["/api/v1/site/health"];
    delete state.failures["/api/v1/content/counts"];
    await schema.getByRole("button", {name:"Retry", exact:true}).click();
    await schema.getByText("Version 229, as this build requires").waitFor();
    await health.locator('tr[data-check="database"]').getByText("PostgreSQL 17.2").waitFor();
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
    assert.equal(await box.getByText("Statistics collection is off.").count(), 0);

    // No views: no numbers, and a note when collection is off; a zero previous week has no percentage.
    state.analytics = {...state.analytics, enabled:false, views:0, previous_views:0, listing_views:0, entrances:0, top_articles:[],
      days:state.analytics.days.map(({date}) => ({date, views:0}))};
    await page.reload();
    await box.getByText("No views in the last 7 days.").waitFor();
    await box.getByText("Statistics collection is off.").waitFor();
    assert.equal(await box.locator(".ps-analytics-total").count(), 0);
    assert.equal(await box.getByRole("link", {name:"View all statistics", exact:true}).count(), 1);

    state.analytics = {...state.analytics, enabled:true, views:5, days:state.analytics.days.map(({date}, index) => ({date, views:index === 6 ? 5 : 0}))};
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

test("readers without site.operate see the analytics box only when the session allows it", {timeout:90_000}, async () => {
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
