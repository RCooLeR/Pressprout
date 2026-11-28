import assert from "node:assert/strict";
import test from "node:test";
import {id, isoDay, openDesk, origin, today} from "./downloads-fixture.mjs";

const day = 86_400_000;

test("Edit download adds versions, revokes grants, sets the password and shows statistics", {timeout: 90_000}, async () => {
  const {browser, page, requests, errors, data} = await openDesk();
  try {
    await page.goto(origin + "/admin/downloads");
    await page.getByRole("link", {name: "Field guide", exact: true}).click();
    await page.waitForURL(origin + `/admin/downloads/${id(1)}`);
    await page.getByRole("heading", {name: "Edit download"}).waitFor();
    await page.getByRole("heading", {name: "Field guide", level: 2}).waitFor();
    await page.getByText(id(1), {exact: true}).waitFor();

    // Status and limits show what the package stores.
    const status = page.getByRole("region", {name: "Status"});
    for (const text of ["Active", "No expiry", "Any time", "1,284", "212"]) await status.getByText(text, {exact: true}).first().waitFor();
    const limits = page.getByRole("region", {name: "Limits"});
    await limits.getByText("212 of 500 issued").waitFor();
    await limits.getByText("3 downloads").waitFor();
    await limits.getByText("Unlimited").waitFor();
    assert.equal(await status.getByRole("link", {name: "View log"}).getAttribute("href"), `/admin/downloads/logs?package=${id(1)}`);

    // Versions: newest first with their own counts; a version comes from the media library.
    const versions = page.getByRole("region", {name: "Versions and files"});
    const files = versions.getByRole("region", {name: "Bound file versions"});
    await files.getByRole("row").filter({hasText: "field-guide-v2.pdf"}).getByText("Newest").waitFor();
    await files.getByRole("row").filter({hasText: "field-guide.pdf"}).getByRole("cell", {name: "1,223"}).waitFor();
    assert.equal(await files.getByRole("link", {name: "field-guide.pdf"}).getAttribute("href"), `/admin/media?item=${id(510)}&version=${id(10)}&tab=versions`);
    await versions.getByRole("button", {name: "Add version from the media library"}).click();
    const picker = page.getByRole("dialog", {name: "Add versions to “Field guide”"});
    await picker.waitFor();
    await picker.getByRole("button", {name: "field-guide-v3.pdf", exact: true}).click();
    assert.equal(await picker.getByRole("button", {name: "field-guide-v2.pdf", exact: true}).isDisabled(), true, "a bound version cannot be picked again");
    await picker.getByRole("button", {name: "Add to download"}).click();
    await page.getByRole("status").filter({hasText: "Version added."}).waitFor();
    await files.getByRole("row").filter({hasText: "field-guide-v3.pdf"}).getByText("Newest").waitFor();
    assert.deepEqual(data.added, [id(20)]);

    // Grants: newest first, the account only as bound or not, one revoked after a question.
    const grants = page.getByRole("region", {name: "Grants"});
    const first = grants.getByRole("row").filter({hasText: "00000000"}).first();
    await first.waitFor();
    await grants.getByRole("row").filter({hasText: "field-guide-v2.pdf"}).getByText("Bound").waitFor();
    await grants.getByRole("row").filter({hasText: "field-guide.pdf"}).getByText("Expired").waitFor();
    await grants.getByRole("row").filter({hasText: "field-guide-v2.pdf"}).getByText("1 of 3").waitFor();
    assert.equal(await grants.getByRole("button", {name: /^Revoke grant/}).count(), 1, "only the active grant can be revoked");
    page.once("dialog", dialog => void dialog.accept());
    await grants.getByRole("button", {name: "Revoke grant 00000000"}).click();
    await grants.getByText("Grant 00000000 revoked.").waitFor();
    await grants.getByRole("row").filter({hasText: "field-guide-v2.pdf"}).getByText("Revoked").waitFor();
    assert.deepEqual(data.revokedGrants, [id(901)]);
    assert.equal(await page.content().then(html => html.includes("token_digest") || html.includes("account_id")), false);

    // Password: too short is refused in place; a stale version shows the current state.
    const password = page.getByRole("region", {name: "Password"});
    await password.getByText("Off").waitFor();
    const field = password.getByLabel("Password", {exact: true});
    await field.fill("too short");
    assert.equal(await password.getByRole("button", {name: "Set password"}).isDisabled(), true);
    await password.getByText("Use a password of at least 15 characters.").waitFor();
    data.packages[0].password_version = 4;
    data.packages[0].password_protected = true;
    await field.fill("a long enough reader password");
    await password.getByRole("button", {name: "Set password"}).click();
    await password.getByText("Someone else changed the password. Review its state and try again.").waitFor();
    await password.getByText("On", {exact: true}).waitFor();
    await password.getByText("Policy version 4").waitFor();
    await password.getByLabel("New password").fill("another long reader password");
    await password.getByRole("button", {name: "Change password"}).click();
    await password.getByText("Password changed. Readers unlock again with the new one.").waitFor();
    assert.deepEqual(data.passwords.map(entry => entry.tag), ['"0"', '"4"']);
    assert.equal(await password.getByLabel("New password").inputValue(), "");

    // Statistics: the last seven whole UTC days by default, then thirty, then a custom range.
    const statistics = page.getByRole("region", {name: "Statistics"});
    await statistics.getByText("Downloads per day").first().waitFor({state: "attached"});
    const until = new Date(today().getTime() + day).toISOString();
    const week = new Date(today().getTime() - 6 * day).toISOString();
    assert.ok(requests.includes(`GET /api/v1/downloads/packages/${id(1)}/statistics/daily?from=${encodeURIComponent(week)}&until=${encodeURIComponent(until)}`), requests.join("\n"));
    await statistics.getByRole("term").filter({hasText: "GET requests"}).waitFor();
    await statistics.getByText("9,007,199,254,740,993", {exact: true}).waitFor();
    assert.equal(await statistics.locator(".ps-dl-bar").count(), 7);
    await statistics.getByRole("button", {name: "Last 30 days"}).click();
    await page.waitForFunction(() => document.querySelectorAll(".ps-dl-bar").length === 30);
    await statistics.getByLabel("From (UTC)").fill(isoDay(today().getTime() - 40 * day));
    await statistics.getByRole("button", {name: "Show date range"}).click();
    await statistics.getByRole("alert").filter({hasText: "covering at most 31 days"}).waitFor();
    await statistics.getByLabel("From (UTC)").fill(isoDay(today().getTime() - 2 * day));
    await statistics.getByRole("button", {name: "Show date range"}).click();
    await page.waitForFunction(() => document.querySelectorAll(".ps-dl-bar").length === 3);

    // Terms keep the existing editor inside its box.
    const terms = page.getByRole("region", {name: "Download terms"});
    await terms.getByText("Acceptance is required before downloading.").waitFor();
    assert.equal(await terms.getByRole("textbox", {name: "Download terms"}).inputValue(), "Keep it to yourself.");

    // Revoking the download closes it for new versions and reloads the grants.
    page.once("dialog", dialog => void dialog.accept());
    await status.getByRole("button", {name: "Revoke download"}).click();
    await page.getByRole("status").filter({hasText: "Download revoked."}).waitFor();
    await status.getByText("Revoked", {exact: true}).waitFor();
    assert.equal(await versions.getByRole("button", {name: "Add version from the media library"}).isDisabled(), true);
    await versions.getByText("This download is revoked or expired and takes no new versions.").waitFor();
    assert.deepEqual(data.revoked, [id(1)]);
    assert.deepEqual(errors, []);
  } finally {
    await browser.close();
  }
});

test("Edit download opens at statistics, reports a created download and a missing one, in Ukrainian too", {timeout: 60_000}, async () => {
  const {browser, page, errors} = await openDesk();
  try {
    await page.setViewportSize({width: 880, height: 700});
    await page.goto(origin + `/admin/downloads/${id(2)}?box=statistics`);
    const statistics = page.getByRole("region", {name: "Statistics"});
    await statistics.getByRole("button", {name: "Last 7 days"}).waitFor();
    await page.waitForFunction(() => {
      const box = document.getElementById("download-statistics")?.getBoundingClientRect();
      return !!box && box.top < innerHeight && box.bottom > 0;
    });
    const password = page.getByRole("region", {name: "Password"});
    await password.getByText("On", {exact: true}).waitFor();
    await page.getByRole("region", {name: "Limits"}).getByText("5 downloads").waitFor();

    await page.goto(origin + `/admin/downloads/${id(2)}?created=1`);
    await page.getByRole("status").filter({hasText: "Download created."}).waitFor();

    await page.goto(origin + `/admin/downloads/${id(77)}`);
    await page.getByText("This download does not exist on this site.").waitFor();
    assert.equal(await page.getByRole("link", {name: "Back to all downloads"}).getAttribute("href"), "/admin/downloads");

    await page.getByRole("combobox", {name: "Interface language"}).selectOption("uk");
    await page.goto(origin + `/admin/downloads/${id(1)}`);
    await page.getByRole("heading", {name: "Редагувати завантаження"}).waitFor();
    await page.getByRole("region", {name: "Версії та файли"}).getByRole("button", {name: "Додати версію з медіатеки"}).waitFor();
    assert.equal(await page.evaluate(() => document.documentElement.scrollWidth > innerWidth), false);
    assert.deepEqual(errors, []);
  } finally {
    await browser.close();
  }
});
