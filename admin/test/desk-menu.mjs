// The admin menu's entries are links. With the desk stylesheet loaded, entries of sections other
// than the current one fly out on hover or focus, and at phone width the menu is a panel behind
// the top bar's Menu button; openMenuEntry deals with both. Mocked suites without the stylesheet
// see every entry in place.
export function menuEntry(page, name) {
  return page.locator("nav.rc-admin-menu").getByRole("link", {name, exact: true});
}

export async function openMenuEntry(page, name) {
  const entry = menuEntry(page, name).first();
  await entry.waitFor({state: "attached"});
  const frame = page.locator(".rc-admin-menu-frame");
  if (await frame.evaluate(element => getComputedStyle(element).visibility === "hidden")) {
    await page.locator(".rc-admin-bar-menu").click();
  }
  const box = await entry.boundingBox();
  if (!box || box.y < 0 || box.x < 0) {
    await page.locator(".rc-admin-menu-section").filter({has: page.getByRole("link", {name, exact: true})})
      .locator(".rc-admin-menu-top").hover();
  }
  await entry.click();
  // Leave the menu, as a reader does, so a flyout under the pointer does not cover the screen.
  await page.mouse.move(1, 1);
}

// Reloading used to land on the article library. Desk addresses now reopen the screen they name,
// so suites that reload to check stored state and then pick from the library load the index.
export async function reloadDesk(page) {
  await page.goto(new URL("/admin/", page.url()).href);
}
