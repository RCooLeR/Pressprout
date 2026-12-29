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
  const viewport = page.viewportSize();
  const outside = box => !box || box.y < 0 || box.x < 0 || (!!viewport && box.y + box.height > viewport.height);
  if (outside(await entry.boundingBox())) {
    // Sections can share an entry's name: Analytics and Announcements each have Statistics.
    const top = page.locator(".rc-admin-menu-section").filter({has: page.getByRole("link", {name, exact: true})})
      .first().locator(".rc-admin-menu-top");
    if (!outside(await top.boundingBox())) await top.hover();
  }
  // The sticky menu can be taller than a short window, and a flyout near its bottom still opens
  // downward: no pointer reaches an entry past the window's edge. Follow it as a keyboard reader
  // does, focusing the entry before activating it, as the layout test does.
  if (outside(await entry.boundingBox())) await entry.evaluate(link => { link.focus(); link.click(); });
  else await entry.click();
  // Leave the menu, as a reader does, so a flyout under the pointer does not cover the screen. A
  // navigation cancelled to keep unsaved changes leaves the focus on the entry, and focus also
  // keeps a flyout open.
  await page.mouse.move(1, 1);
  await page.evaluate(() => {
    const active = document.activeElement;
    if (active instanceof HTMLElement && active.closest("nav.rc-admin-menu")) active.blur();
  }).catch(() => undefined);
}

// Reloading used to land on the article library. Desk addresses now reopen the screen they name,
// so suites that reload to check stored state and then pick from the library load the index.
export async function reloadDesk(page) {
  await page.goto(new URL("/admin/", page.url()).href);
}
