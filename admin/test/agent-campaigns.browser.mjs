// A campaign that an agent proposed waits in the approval inbox, opens from there and is carried
// out at once by a person, after the question about pictures that visitors cannot see yet.
import assert from "node:assert/strict";
import test from "node:test";
import {openDesk, origin, id, operatorSession} from "./analytics-fixture.mjs";

const session = {...operatorSession, remote_mcp: true, capabilities: [...operatorSession.capabilities, "agents"]};
const summary = {campaign_id: id(60), title: "Autumn pages", proposer_id: id(99), proposed_at: "2030-01-01T09:00:00Z"};
const member = number => ({content_id: id(400 + number), title: `Page ${number}`, locale: "en", action: number === 3 ? "withdraw" : "publish", revision: number === 3 ? 0 : 2,
  path: `/page-${number}/`, visibility: "public", due_at: "2030-01-08T09:00:00Z", timezone: "UTC", expected_version: 1, expected_generation: 0});

test("a person opens an agent's campaign from the inbox and carries it out at once", async () => {
  const {browser, page, errors} = await openDesk({session});
  const writes = [];
  let authorized;
  const campaign = () => ({...summary, authorized_at: authorized, members: [1, 2, 3].map(member)});
  try {
    await page.route(origin + "/api/v1/agents/requests?**", route => route.fulfill({json: {items: []}}));
    await page.route(origin + "/api/v1/editorial-calendar**", route => route.fulfill({json: {items: []}}));
    await page.route(origin + "/api/v1/editorial-campaigns**", route => {
      const request = route.request(), path = new URL(request.url()).pathname;
      if (path.endsWith("/launch")) { writes.push("launch"); authorized = "2030-01-02T09:00:00Z"; return route.fulfill({json: campaign()}); }
      if (path.endsWith(summary.campaign_id)) return route.fulfill({json: campaign()});
      return route.fulfill({json: {items: [{...summary, authorized_at: authorized}, {...summary, campaign_id: id(61), title: "Spring pages", authorized_at: "2029-01-01T00:00:00Z"}]}});
    });
    await page.route(origin + "/api/v1/content/*/revisions/*/unprepared-pictures", route => {
      const content = new URL(route.request().url()).pathname.split("/")[4];
      writes.push(`pictures ${content}`);
      return route.fulfill({json: {items: content === id(402) ? [{version_id: id(71), placement: "cover", can_prepare: true, name: "harbour.jpg"}] : []}});
    });
    await page.route(origin + "/api/v1/media/versions/*/featured-rendition", route => { writes.push("prepare"); return route.fulfill({json: {}}); });

    await page.goto(origin + "/admin/agents/requests");
    await page.getByRole("heading", {name: "Campaigns waiting for a decision"}).waitFor();
    assert.equal(await page.getByRole("link", {name: "Spring pages"}).count(), 0);
    await page.getByRole("link", {name: "Autumn pages"}).click();
    await page.waitForURL("**/calendar?campaign=" + summary.campaign_id);
    const proposal = page.getByRole("region", {name: "Campaign proposal"});
    await proposal.getByRole("heading", {name: "Autumn pages"}).waitFor();
    const now = proposal.getByRole("button", {name: "Carry out now"});
    page.once("dialog", dialog => { assert.match(dialog.message(), /“Autumn pages”.*All 3 pages/); dialog.dismiss(); });
    await now.click();
    assert.deepEqual(writes, []);
    page.once("dialog", dialog => dialog.accept());
    await now.click();
    await page.getByRole("dialog", {name: "Some pictures are not ready for visitors"}).getByRole("button", {name: "Prepare and continue"}).click();
    await proposal.getByText("Campaign authorized").waitFor();
    assert.deepEqual(writes, [`pictures ${id(401)}`, `pictures ${id(402)}`, "prepare", "launch"]);
    assert.equal(await now.count(), 0);
    assert.deepEqual(errors, []);
  } finally { await browser.close(); }
});

test("the setup card offers the short tool list and names the complete one", async () => {
  const {browser, page, errors} = await openDesk({session});
  try {
    await page.route(origin + "/api/v1/agents/connections?**", route => route.fulfill({json: {items: []}}));
    await page.goto(origin + "/admin/agents");
    // The address needs quotes, because some shells read the question mark themselves.
    await page.getByText(`claude mcp add --transport http pressprout "${origin}/mcp?profile=start"`).waitFor();
    await page.getByText(`use ${origin}/mcp.`, {exact: false}).waitFor();
    assert.deepEqual(errors, []);
  } finally { await browser.close(); }
});
