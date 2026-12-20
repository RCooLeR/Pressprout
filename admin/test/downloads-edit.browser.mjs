import assert from "node:assert/strict";
import test from "node:test";
import {id, isoDay, model, openDesk, origin, today} from "./downloads-fixture.mjs";

const day = 86_400_000;

for (const creating of [false, true]) test(`Download last slot during ${creating ? "creation" : "a concurrent limits edit"}`, {timeout: 90_000}, async () => {
  const {browser, page, errors, data} = await openDesk();
  const item = data.packages[0];
  const files = Array.from({length:49}, (_, index) => ({...data.library[0], version_id:id(101 + index), name:`test-${index}.pdf`}));
  const picker = page.getByRole("dialog");
  const pick = name => picker.getByRole("button", {name, exact:true}).press("Space");
  try {
    if (creating) {
      data.library.push(...files);
      await page.goto(origin + "/admin/downloads/new");
      await page.getByRole("button", {name:"Choose files from the media library"}).click();
      for (const file of files) await pick(file.name);
      await picker.getByRole("button", {name:"Use these files"}).click();
      await page.getByRole("button", {name:"Add more files"}).click();
    } else {
      Object.assign(item, {versions:files, version_count:49, grant_quota:0, grants_issued:0, download_limit:0});
      data.grants = [];
      await page.goto(origin + "/admin/downloads/" + item.package_id);
      await page.getByLabel("Grant quota", {exact:true}).fill("100");
      Object.assign(item, {revision:2, download_limit:5});
      await page.getByRole("button", {name:"Add version from the media library"}).click();
    }
    await pick("field-guide-v3.pdf");
    await pick("seed-list.csv");
    await picker.getByRole("alert").filter({hasText:"Deselect extra files"}).waitFor();
    const confirm = picker.getByRole("button", {name:creating ? "Use these files" : "Add to download"});
    assert.equal(await confirm.isDisabled(), true);
    await pick("field-guide-v3.pdf");
    await confirm.click();
    if (creating) {
      await page.getByRole("button", {name:"Create download"}).click();
      await page.waitForURL(origin + "/admin/downloads/" + id(50) + "?created=1");
      assert.deepEqual(data.created.version_ids, [...files.map(file => file.version_id), id(21)]);
    } else {
      await page.getByRole("status").filter({hasText:"Version added."}).waitFor();
      assert.deepEqual(data.added, [id(21)]);
      await page.getByRole("button", {name:"Save limits"}).click();
      await page.getByText("The download changed elsewhere and was reloaded.").waitFor();
      assert.equal(data.limits[0].tag, '"1"');
      assert.equal(item.download_limit, 5);
      assert.equal(await page.getByLabel("Download limit per grant", {exact:true}).inputValue(), "5");
    }
    assert.deepEqual(errors, []);
  } finally { await browser.close(); }
});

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
    assert.equal(await limits.getByLabel("Grant quota", {exact: true}).inputValue(), "500");
    assert.equal(await limits.getByLabel("Download limit per grant", {exact: true}).inputValue(), "3");
    assert.equal(await limits.getByLabel("Download limit per account", {exact: true}).inputValue(), "0");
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
    assert.equal(await page.getByRole("region", {name: "Limits"}).getByLabel("Download limit per account", {exact: true}).inputValue(), "5");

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

test("Edit download renames the title and takes the current download after a stale save", {timeout: 60_000}, async () => {
  const {browser, page, data, errors} = await openDesk();
  try {
    await page.goto(origin + `/admin/downloads/${id(1)}`);
    await page.getByRole("heading", {name: "Field guide", level: 2}).waitFor();
    await page.getByRole("button", {name: "Edit title"}).click();
    const field = page.getByRole("textbox", {name: "Title"});
    assert.equal(await field.inputValue(), "Field guide");
    assert.equal(await field.evaluate(element => document.activeElement === element), true, "the title field takes focus");
    await field.fill("   ");
    assert.equal(await page.getByRole("button", {name: "Save", exact: true}).isDisabled(), true, "a blank title cannot be saved");
    await field.fill("Field guide 2027");
    await page.getByRole("button", {name: "Save", exact: true}).click();
    await page.getByRole("heading", {name: "Field guide 2027", level: 2}).waitFor();
    await page.getByRole("status").filter({hasText: "Title saved."}).waitFor();
    assert.deepEqual(data.labels, [{tag: '"1"', label: "Field guide 2027"}]);

    // Cancel leaves the title alone.
    await page.getByRole("button", {name: "Edit title"}).click();
    await page.getByRole("textbox", {name: "Title"}).fill("Never saved");
    await page.getByRole("button", {name: "Cancel"}).click();
    await page.getByRole("heading", {name: "Field guide 2027", level: 2}).waitFor();
    assert.equal(data.labels.length, 1);

    // Someone else renamed it meanwhile: the save is refused and the screen shows the current one.
    data.packages[0].label = "Renamed elsewhere";
    data.packages[0].revision = 7;
    await page.getByRole("button", {name: "Edit title"}).click();
    await page.getByRole("textbox", {name: "Title"}).fill("My late rename");
    await page.getByRole("button", {name: "Save", exact: true}).click();
    await page.getByText("The download changed elsewhere and was reloaded.").waitFor();
    await page.getByRole("heading", {name: "Renamed elsewhere", level: 2}).waitFor();
    assert.equal(data.labels[1].tag, '"2"');
    assert.equal(data.packages[0].label, "Renamed elsewhere");
    assert.deepEqual(errors, []);
  } finally {
    await browser.close();
  }
});

test("a quota-only change preserves a grant expiring in the final second of the same minute", {timeout: 90_000}, async () => {
  const {browser, page, data, errors} = await openDesk();
  const minute = new Date(Date.now() + day).toISOString().slice(0, 16);
  const expiry = minute + ":59.999999Z";
  data.packages[0].expires_at = expiry;
  data.grants[0].expires_at = minute + ":59Z";
  try {
    await page.goto(origin + `/admin/downloads/${id(1)}`);
    const limits = page.getByRole("region", {name: "Limits"});
    assert.equal(await limits.getByLabel("Expiry (UTC)", {exact: true}).inputValue(), minute + ":59");
    await limits.getByLabel("Grant quota", {exact: true}).fill("600");
    await limits.getByRole("button", {name: "Save limits"}).click();
    await page.getByRole("status").filter({hasText: "Limits saved."}).waitFor();
    assert.equal(data.limits[0].body.expires_at, expiry);
    assert.deepEqual(errors, []);
  } finally {
    await browser.close();
  }
});

test("Edit download previews and confirms limit changes, then saves them at the revision", {timeout: 90_000}, async () => {
  const {browser, page, data, errors} = await openDesk();
  try {
    await page.goto(origin + `/admin/downloads/${id(1)}`);
    const limits = page.getByRole("region", {name: "Limits"});
    const perGrant = limits.getByLabel("Download limit per grant", {exact: true});
    await perGrant.waitFor();
    assert.equal(await limits.getByLabel("Grant quota", {exact: true}).inputValue(), "500");
    assert.equal(await perGrant.inputValue(), "3");
    assert.equal(await limits.getByLabel("No expiry").isChecked(), true);
    assert.equal(await limits.getByRole("button", {name: "Save limits"}).isDisabled(), true, "nothing changed yet");

    // The account requirement is fixed at creation: unlimited stays read-only.
    const account = limits.getByLabel("Download limit per account", {exact: true});
    assert.equal(await account.getAttribute("readonly"), "");
    await limits.getByText("The account requirement is fixed when the download is created, so this stays unlimited.").waitFor();

    // A limit the issued grant already reached asks first; Cancel changes nothing.
    await perGrant.fill("1");
    await limits.getByRole("button", {name: "Save limits"}).click();
    const dialog = page.getByRole("dialog", {name: "Save these limits?"});
    await dialog.getByText("Active grants that stop because they reached the new download limit: 1.").waitFor();
    assert.equal(await dialog.getByText("expire earlier").count(), 0);
    await dialog.getByRole("button", {name: "Cancel"}).click();
    assert.deepEqual(data.limits, []);
    await limits.getByRole("button", {name: "Save limits"}).click();
    await page.getByRole("dialog", {name: "Save these limits?"}).getByRole("button", {name: "Save limits"}).click();
    await page.getByRole("status").filter({hasText: "Limits saved. Active grants that stop because they reached the new download limit: 1."}).waitFor();
    assert.deepEqual(data.limits.map(entry => [entry.tag, entry.body]), [['"1"', {quota: 500, download_limit: 1, account_download_limit: 0, expires_at: null}]]);
    assert.equal(await perGrant.inputValue(), "1");
    await page.getByRole("region", {name: "Grants"}).getByText("Used up").waitFor();
    assert.equal(data.packages[0].revision, 2);

    // A quota already used up says so; an expiry that shortens a grant says how many.
    const quota = limits.getByLabel("Grant quota", {exact: true});
    await quota.fill("200");
    await limits.getByRole("button", {name: "Save limits"}).click();
    const reached = page.getByRole("dialog", {name: "Save these limits?"});
    await reached.getByText("The grant quota is reached, so no new grants can be issued.").waitFor();
    await reached.getByRole("button", {name: "Cancel"}).click();
    await quota.fill("500");
    await limits.getByLabel("No expiry").uncheck();
    const expiry = limits.getByLabel("Expiry (UTC)", {exact: true});
    await expiry.fill("2000-01-01T00:00");
    await limits.getByText("Choose a time in the future.").waitFor();
    assert.equal(await limits.getByRole("button", {name: "Save limits"}).isDisabled(), true);
    await expiry.fill(new Date(Date.now() + 3_600_000).toISOString().slice(0, 16));
    await limits.getByRole("button", {name: "Save limits"}).click();
    const shorter = page.getByRole("dialog", {name: "Save these limits?"});
    await shorter.getByText("Active grants that now expire earlier: 1.").waitFor();
    await shorter.getByRole("button", {name: "Save limits"}).click();
    await page.getByRole("status").filter({hasText: "Active grants that now expire earlier: 1."}).waitFor();
    assert.equal(data.limits[1].tag, '"2"');
    assert.match(data.limits[1].body.expires_at, /^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:00Z$/);
    const status = page.getByRole("region", {name: "Status"});
    await status.getByRole("term").filter({hasText: "Expires"}).waitFor();
    assert.equal(await status.getByText("No expiry").count(), 0);

    // Removing the expiry again; the mock still counts the grant at the lower limit as live, so it asks again.
    await limits.getByLabel("No expiry").check();
    await limits.getByRole("button", {name: "Save limits"}).click();
    await page.getByRole("dialog", {name: "Save these limits?"}).getByRole("button", {name: "Save limits"}).click();
    for (let wait = 0; wait < 50 && data.limits.length < 3; wait++) await page.waitForTimeout(100);
    assert.equal(data.limits[2].body.expires_at, null);

    // Another operator changed the download meanwhile: the save is refused and the new state shows.
    data.packages[0].revision = 40;
    data.packages[0].grant_quota = 321;
    await quota.fill("600");
    await limits.getByRole("button", {name: "Save limits"}).click();
    await page.getByRole("dialog", {name: "Save these limits?"}).getByRole("button", {name: "Save limits"}).click();
    await page.getByText("The download changed elsewhere and was reloaded.").waitFor();
    assert.equal(await quota.inputValue(), "321");
    assert.deepEqual(errors, []);
  } finally {
    await browser.close();
  }
});

test("Edit download limits: an account limit needs 1 or more, and a revoked download shows its limits read-only", {timeout: 60_000}, async () => {
  const {browser, page, data, errors} = await openDesk();
  try {
    await page.goto(origin + `/admin/downloads/${id(2)}`);
    const limits = page.getByRole("region", {name: "Limits"});
    const account = limits.getByLabel("Download limit per account", {exact: true});
    assert.equal(await account.inputValue(), "5");
    assert.equal(await account.getAttribute("readonly"), null);
    await account.fill("0");
    await limits.getByText("Enter a whole number from 1 to 9223372036854775807.").waitFor();
    assert.equal(await limits.getByRole("button", {name: "Save limits"}).isDisabled(), true);
    await account.fill("8");
    await limits.getByRole("button", {name: "Save limits"}).click();
    await page.getByRole("status").filter({hasText: "Limits saved."}).waitFor();
    assert.equal(data.limits[0].body.account_download_limit, 8);

    await page.goto(origin + `/admin/downloads/${id(3)}`);
    const revoked = page.getByRole("region", {name: "Limits"});
    await revoked.getByText("A revoked download keeps its limits.").waitFor();
    assert.equal(await revoked.getByRole("button", {name: "Save limits"}).count(), 0);
    assert.equal(await revoked.getByRole("textbox").count(), 0);
    assert.deepEqual(errors, []);
  } finally {
    await browser.close();
  }
});

test("Edit download saves version notes, handles a stale save and refuses notes over 4096 bytes", {timeout: 60_000}, async () => {
  const {browser, page, data, errors} = await openDesk();
  try {
    await page.goto(origin + `/admin/downloads/${id(1)}`);
    const versions = page.getByRole("region", {name: "Versions and files"});
    await versions.getByText("Recipients see each version’s notes on the download’s terms page.").waitFor();
    assert.equal(await versions.getByText("No notes").count(), 2);
    await versions.getByRole("button", {name: "Edit notes for field-guide-v2.pdf"}).click();
    const notes = versions.getByRole("textbox", {name: "Notes for field-guide-v2.pdf"});
    await notes.fill("Line one\nLine two");
    await versions.getByText("17 of 4,096 bytes").waitFor();
    await versions.getByRole("button", {name: "Save", exact: true}).click();
    await versions.getByText("Notes saved.").waitFor();
    assert.deepEqual(data.notes, [{tag: '"0"', version: id(11), notes: "Line one\nLine two"}]);
    const shown = versions.locator(".ps-dl-notes-text");
    assert.equal(await shown.innerText(), "Line one\nLine two");
    assert.equal(await shown.evaluate(element => getComputedStyle(element).whiteSpace), "pre-wrap");

    // A second save uses the new revision; a stale one shows a warning and the current notes.
    data.packages[0].versions[0].notes = "Written elsewhere";
    data.packages[0].versions[0].notes_revision = 6;
    await versions.getByRole("button", {name: "Edit notes for field-guide-v2.pdf"}).click();
    await notes.fill("My late notes");
    await versions.getByRole("button", {name: "Save", exact: true}).click();
    await versions.getByText("The notes changed elsewhere. The current notes are shown.").waitFor();
    await versions.getByText("Written elsewhere").waitFor();
    assert.equal(data.notes[1].tag, '"1"');

    // Over the limit: counted in UTF-8 bytes, so 2049 two-byte letters are too many.
    await versions.getByRole("button", {name: "Edit notes for field-guide.pdf"}).click();
    await versions.getByRole("textbox", {name: "Notes for field-guide.pdf"}).fill("é".repeat(2049));
    await versions.getByText("4,098 of 4,096 bytes").waitFor();
    await versions.getByText("The notes are too long.").waitFor();
    assert.equal(await versions.getByRole("button", {name: "Save", exact: true}).isDisabled(), true);
    await versions.getByRole("button", {name: "Cancel"}).click();
    assert.equal(data.notes.length, 2);
    assert.deepEqual(errors, []);
  } finally {
    await browser.close();
  }
});

test("Edit download removes a version only when no grant names it and another version stays", {timeout: 60_000}, async () => {
  const {browser, page, data, errors} = await openDesk();
  try {
    await page.goto(origin + `/admin/downloads/${id(1)}`);
    const versions = page.getByRole("region", {name: "Versions and files"});
    const granted = versions.getByRole("button", {name: "Cannot remove field-guide-v2.pdf: grants were issued for this version."});
    await granted.waitFor();
    assert.equal(await granted.isDisabled(), true);
    assert.equal(await versions.getByRole("button", {name: /^Cannot remove field-guide\.pdf: grants/}).isDisabled(), true);

    // An added version has no grants yet, so it can go again.
    await versions.getByRole("button", {name: "Add version from the media library"}).click();
    const picker = page.getByRole("dialog", {name: "Add versions to “Field guide”"});
    await picker.getByRole("button", {name: "field-guide-v3.pdf", exact: true}).click();
    await picker.getByRole("button", {name: "Add to download"}).click();
    const remove = versions.getByRole("button", {name: "Remove field-guide-v3.pdf"});
    await remove.waitFor();
    assert.equal(await remove.isDisabled(), false);
    await remove.click();
    const dialog = page.getByRole("dialog", {name: "Remove this version?"});
    await dialog.getByText("No grant names it", {exact: false}).waitFor();
    await dialog.getByRole("button", {name: "Cancel"}).click();
    assert.deepEqual(data.removed, []);
    await remove.click();
    await page.getByRole("dialog", {name: "Remove this version?"}).getByRole("button", {name: "Remove version"}).click();
    await page.getByRole("status").filter({hasText: "Version field-guide-v3.pdf removed."}).waitFor();
    assert.deepEqual(data.removed, [id(20)]);
    assert.equal(await versions.getByText("field-guide-v3.pdf").count(), 0);

    // The only version of a download stays.
    await page.goto(origin + `/admin/downloads/${id(2)}`);
    const only = page.getByRole("region", {name: "Versions and files"})
      .getByRole("button", {name: "Cannot remove planting-calendar.xlsx: a download keeps at least one version."});
    await only.waitFor();
    assert.equal(await only.isDisabled(), true);
    assert.deepEqual(errors, []);
  } finally {
    await browser.close();
  }
});

test("Edit download issues a grant, shows its token once and never stores it", {timeout: 90_000}, async () => {
  const {browser, page, data, requests, errors} = await openDesk();
  try {
    Object.assign(data.packages[0].versions[0], {name: "field-guide.pdf", sha256: "b".repeat(64)});
    await page.context().grantPermissions(["clipboard-read", "clipboard-write"], {origin});
    await page.goto(origin + `/admin/downloads/${id(1)}`);
    const grants = page.getByRole("region", {name: "Grants"});
    await grants.getByRole("button", {name: "Issue grant"}).click();
    const versions = grants.getByLabel("Version");
    const options = await versions.locator("option").allTextContents();
    assert.match(options[0], /^field-guide.pdf · .* UTC · b{12}$/);
    assert.match(options[1], /^field-guide.pdf · .* UTC · 9f2ca{8}$/);
    await versions.selectOption(id(10));
    assert.deepEqual(await grants.getByLabel("Lifetime").locator("option").allTextContents(), ["15 minutes", "1 hour", "6 hours", "24 hours"]);
    assert.equal(await grants.getByLabel("Lifetime").inputValue(), "900");
    assert.equal(await grants.getByRole("group", {name: "Account"}).count(), 0, "no account picker without an account limit");
    await grants.getByLabel("Lifetime").selectOption("3600");
    await grants.getByRole("button", {name: "Issue grant"}).click();

    const token = grants.getByLabel("Token", {exact: true});
    await token.waitFor();
    assert.equal(await token.inputValue(), "pp_grant_SECRET-TOKEN-123");
    assert.equal(await token.getAttribute("readonly"), "");
    await grants.getByText("Copy the token now. It is not shown again.").waitFor();
    assert.match(await grants.getByLabel("Direct download URL").inputValue(), /^https:\/\/public\.example\/downloads\/grant\//);
    assert.match(await grants.getByLabel("Browser link").inputValue(), /^https:\/\/public\.example\/downloads\/terms\//);
    assert.equal(data.issued.length, 1);
    assert.equal(data.issued[0].version_id, id(10));
    assert.equal(data.issued[0].ttl_seconds, 3600);
    assert.ok(data.issued[0].idempotency_key.length >= 16 && data.issued[0].idempotency_key.length <= 128);
    assert.equal("account_id" in data.issued[0], false);
    await grants.getByRole("button", {name: "Copy"}).click();
    await grants.getByText("Token copied.").waitFor();
    assert.equal(await page.evaluate(() => navigator.clipboard.readText()), "pp_grant_SECRET-TOKEN-123");
    const listsBefore = requests.filter(request => request.startsWith(`GET /api/v1/downloads/packages/${id(1)}/grants`)).length;

    // Done clears the token from the page and reloads the list; nothing else holds it.
    await grants.getByRole("button", {name: "Done"}).click();
    await grants.getByRole("button", {name: "Issue grant"}).waitFor();
    assert.equal(await page.content().then(html => html.includes("SECRET-TOKEN")), false);
    assert.equal(await page.evaluate(() => JSON.stringify(localStorage) + JSON.stringify(sessionStorage) + location.href).then(text => text.includes("SECRET-TOKEN")), false);
    await page.waitForFunction(() => true);
    assert.ok(requests.filter(request => request.startsWith(`GET /api/v1/downloads/packages/${id(1)}/grants`)).length > listsBefore);
    assert.deepEqual(errors, []);
  } finally {
    await browser.close();
  }
});

test("Downloads-only operators issue an account grant by ID without directory access", async () => {
  const {browser, page, data, requests} = await openDesk({extra: async (route, url) => {
    if (url.pathname !== "/api/v1/session") return false;
    await route.fulfill({json: {username: "operator", role: "custom", site_id: id(98), user_id: id(99),
      public_origin: "https://public.example", capabilities: ["downloads"]}});
    return true;
  }});
  try {
    await page.goto(origin + `/admin/downloads/${id(2)}`);
    const grants = page.getByRole("region", {name: "Grants"});
    await grants.getByRole("button", {name: "Issue grant"}).click();
    await grants.getByLabel("Account ID").fill(id(602));
    await grants.getByRole("button", {name: "Issue grant"}).click();
    await grants.getByLabel("Browser link").waitFor();
    assert.equal(data.issued[0].account_id, id(602));
    assert.equal(requests.some(request => request.startsWith("GET /api/v1/users")), false);
  } finally {
    await browser.close();
  }
});

test("Ineligible publication hides delivery actions and historical versions can be archived", async () => {
  const {browser, page, data} = await openDesk();
  Object.assign(data.packages[0], {publication_unavailable: true, public_version_id: id(11), public_url: "https://public.example/download"});
  data.packages[0].versions[1].archivable = true;
  try {
    await page.goto(origin + `/admin/downloads/${id(1)}`);
    await page.getByText(/The linked article changed/).first().waitFor();
    assert.equal(await page.getByRole("textbox", {name: "Public URL", exact: true}).count(), 0);
    assert.equal(await page.getByRole("button", {name: "Issue grant"}).count(), 0);
    await page.getByRole("button", {name: "Remove field-guide.pdf"}).click();
    const dialog = page.getByRole("dialog", {name: "Remove this version?"});
    await dialog.getByText(/Historical grants/).waitFor();
    await dialog.getByRole("button", {name: "Remove version"}).click();
    await page.getByText("Version field-guide.pdf removed.").waitFor();
    assert.deepEqual(data.removed, [id(10)]);
  } finally {
    await browser.close();
  }
});

test("Edit download issues a grant for an account, retrying with the same key", {timeout: 90_000}, async () => {
  let failures = 0;
  const extra = async (route, url, request) => {
    if (request.method() !== "POST" || !url.pathname.endsWith("/grants") || failures++ > 0) return false;
    await route.fulfill({status: 503, json: {type: "urn:pressprout:problem:download-grant-key", title: "No key", detail: "The server holds no grant key.", status: 503}});
    return true;
  };
  const {browser, page, data, errors} = await openDesk({extra});
  try {
    await page.goto(origin + `/admin/downloads/${id(2)}`);
    const grants = page.getByRole("region", {name: "Grants"});
    await grants.getByRole("button", {name: "Issue grant"}).click();
    const submit = grants.getByRole("button", {name: "Issue grant"});
    assert.equal(await submit.isDisabled(), true, "an account is required first");
    await grants.getByLabel("Search accounts").fill("al");
    await grants.getByRole("radio", {name: "alder"}).waitFor();
    await grants.getByRole("radio", {name: "birch"}).waitFor({state: "detached"});
    await grants.getByRole("radio", {name: "alma"}).check();
    await grants.getByText("Selected: alma").waitFor();
    await submit.click();
    await grants.getByText("The server has no grant key, so grants cannot be issued from the desk.").waitFor();
    await submit.click();
    await grants.getByLabel("Token", {exact: true}).waitFor();
    assert.equal(data.issued.length, 1, "the failed attempt never reached the model");
    assert.equal(data.issued[0].account_id, id(602));
    assert.equal(data.issued[0].ttl_seconds, 900);
    await grants.getByRole("button", {name: "Done"}).click();
    assert.deepEqual(errors, []);
  } finally {
    await browser.close();
  }
});

test("Edit download reuses the idempotency key for a retry and takes a new one when the details change", {timeout: 90_000}, async () => {
  const keys = [];
  let failures = 0;
  const extra = async (route, url, request) => {
    if (request.method() !== "POST" || !url.pathname.endsWith("/grants")) return false;
    keys.push(request.postDataJSON());
    if (failures++ >= 2) return false;
    await route.fulfill({status: 503, json: {type: "urn:pressprout:problem:download-grant-key", title: "No key", detail: "The server holds no grant key.", status: 503}});
    return true;
  };
  const {browser, page, errors} = await openDesk({extra});
  try {
    await page.goto(origin + `/admin/downloads/${id(1)}`);
    const grants = page.getByRole("region", {name: "Grants"});
    await grants.getByRole("button", {name: "Issue grant"}).click();
    const submit = grants.getByRole("button", {name: "Issue grant"});
    await submit.click();
    await grants.getByText("The server has no grant key", {exact: false}).waitFor();
    await submit.click();
    await page.waitForFunction(() => document.body.textContent.includes("The server has no grant key"));
    await grants.getByLabel("Lifetime").selectOption("21600");
    await submit.click();
    await grants.getByLabel("Token", {exact: true}).waitFor();
    assert.equal(keys.length, 3);
    assert.equal(keys[0].idempotency_key, keys[1].idempotency_key, "the same submission retries with its key");
    assert.notEqual(keys[1].idempotency_key, keys[2].idempotency_key, "changed details take a new key");
    assert.equal(keys[2].ttl_seconds, 21_600);
    assert.deepEqual(errors, []);
  } finally {
    await browser.close();
  }
});

test("Edit download explains that grants need a server grant key when it has none", {timeout: 60_000}, async () => {
  const data = model();
  data.canIssue = false;
  const {browser, page, errors} = await openDesk({data});
  try {
    await page.goto(origin + `/admin/downloads/${id(1)}`);
    const grants = page.getByRole("region", {name: "Grants"});
    await grants.getByText("Grants can be issued from the desk once the server starts with PRESSPROUT_DOWNLOAD_GRANT_KEY_FILE.").waitFor();
    assert.equal(await grants.getByRole("button", {name: "Issue grant"}).count(), 0);
    await page.setViewportSize({width: 390, height: 800});
    assert.equal(await page.evaluate(() => document.documentElement.scrollWidth > innerWidth), false);
    assert.deepEqual(errors, []);
  } finally {
    await browser.close();
  }
});

test("A public download keeps its address across version changes and can be withdrawn without a grant key", {timeout: 90_000}, async () => {
  const data = model();
  data.canIssue = false;
  const item = data.packages[0];
  Object.assign(item, {grant_quota: 0, download_limit: 0, terms_required: false});
  const address = "https://public.example/download/public/" + item.package_id;
  const writes = [];
  const {browser, page, errors} = await openDesk({data, extra: async (route, url, request) => {
    if (url.pathname !== "/api/v1/downloads/packages/" + item.package_id + "/public") return false;
    const body = request.postDataJSON();
    writes.push([request.method(), request.headers()["if-match"], body]);
    item.revision++;
    item.public_version_id = body.version_id;
    item.public_url = body.withdraw ? undefined : address;
    await route.fulfill({json: item});
    return true;
  }});
  try {
    await page.goto(origin + "/admin/downloads/" + item.package_id);
    const box = page.getByRole("region", {name: "Public URL"});
    const version = box.getByRole("combobox", {name: "Version"});
    const publish = box.getByRole("button", {name: "Publish", exact: true});
    const link = box.getByRole("textbox", {name: "Public URL"});
    await box.getByText("Off", {exact: true}).waitFor();
    assert.ok(await publish.isDisabled());
    for (const value of [id(11), id(10)]) {
      await version.selectOption(value);
      await publish.click();
      await version.locator('option[value="' + value + '"]').filter({hasText: "Public"}).waitFor({state: "attached"});
      assert.equal(await link.inputValue(), address);
    }
    await page.goto(origin + "/admin/downloads");
    await page.getByRole("row").filter({hasText: "Field guide"}).getByText("Public", {exact: true}).waitFor();
    await page.goto(origin + "/admin/downloads/" + item.package_id);
    await box.getByRole("button", {name: "Unpublish"}).click();
    await box.getByText("Off", {exact: true}).waitFor();
    assert.equal(await link.count(), 0);
    assert.deepEqual(writes, [["PUT", '"1"', {version_id: id(11)}], ["PUT", '"2"', {version_id: id(10)}], ["PUT", '"3"', {withdraw: true}]]);
    await page.goto(origin + "/admin/downloads/" + id(2));
    await box.getByText("Off", {exact: true}).waitFor();
    assert.equal(await publish.count(), 0);
    assert.deepEqual(errors, []);
  } finally {
    await browser.close();
  }
});
