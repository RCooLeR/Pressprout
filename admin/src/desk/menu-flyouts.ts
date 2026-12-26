// Flyout direction and tall-menu sticky scrolling for the admin menu of @rcooler/react-admin.
// 1. A section's submenu flies out beside it, top-aligned; near the bottom of the window that
//    would push its last entries off screen, so before a flyout opens this measures it and marks
//    the section data-flyout="up", which _shell.scss aligns to the section's bottom instead.
// 2. When an expanded desktop menu is taller than the viewport, sticky `top: 44px` pins the top
//    and clips the bottom (including "Collapse menu"). Shifting `top` to `viewportHeight - menuHeight`
//    lets the menu scroll naturally with the page until its bottom reaches the viewport edge, while
//    keeping `overflow: visible` so hover flyouts at `left: 100%` are never clipped.
import {useEffect} from "react";

const margin = 8;

/** Whether a flyout of the given height fits below the section's top, or fits better above. */
export function flyoutOpensUp(sectionTop: number, sectionBottom: number, flyoutHeight: number, viewportHeight: number) {
  const below = viewportHeight - sectionTop - margin;
  const above = sectionBottom - margin;
  return flyoutHeight > below && above > below;
}

/** Sticky top offset for the desktop sidebar: pinned below the bar when it fits, or anchored to the bottom edge when taller. */
export function menuStickyTop(menuHeight: number, barHeight: number, viewportHeight: number): number | undefined {
  const available = viewportHeight - barHeight;
  if (menuHeight <= available) return undefined;
  return viewportHeight - menuHeight;
}

function place(section: HTMLElement) {
  const flyout = section.querySelector<HTMLElement>(":scope > .rc-admin-menu-sub");
  // Only absolutely positioned submenus fly out; the current section's and the phone panel's are in flow.
  if (!flyout || getComputedStyle(flyout).position !== "absolute") {
    delete section.dataset.flyout;
    return;
  }
  const box = section.getBoundingClientRect();
  if (flyoutOpensUp(box.top, box.bottom, flyout.offsetHeight, window.innerHeight)) section.dataset.flyout = "up";
  else delete section.dataset.flyout;
}

function syncMenuSticky() {
  const menu = document.querySelector<HTMLElement>("nav.rc-admin-menu");
  if (!menu) return;
  if (getComputedStyle(menu).position !== "sticky") {
    menu.style.removeProperty("top");
    return;
  }
  const bar = document.querySelector<HTMLElement>(".rc-admin-bar");
  const barHeight = bar ? bar.offsetHeight : 44;
  const offset = menuStickyTop(menu.offsetHeight, barHeight, window.innerHeight);
  if (offset === undefined) menu.style.removeProperty("top");
  else menu.style.top = `${Math.round(offset)}px`;
}

/** Measures each section flyout as it opens and keeps tall menus scrollable without clipping flyouts. */
export function useMenuFlyouts() {
  useEffect(() => {
    const prepare = (event: Event) => {
      if (!(event.target instanceof Element)) return;
      const section = event.target.closest<HTMLElement>("nav.rc-admin-menu .rc-admin-menu-section");
      if (section) place(section);
    };
    let raf = 0;
    const scheduleSync = () => {
      if (raf) cancelAnimationFrame(raf);
      raf = requestAnimationFrame(() => {
        raf = 0;
        syncMenuSticky();
      });
    };
    scheduleSync();
    const menu = document.querySelector<HTMLElement>("nav.rc-admin-menu");
    const resizeObserver = typeof ResizeObserver === "function" && menu ? new ResizeObserver(scheduleSync) : undefined;
    if (resizeObserver && menu) resizeObserver.observe(menu);
    window.addEventListener("resize", scheduleSync);
    document.addEventListener("pointerover", prepare, true);
    document.addEventListener("focusin", prepare, true);
    return () => {
      if (raf) cancelAnimationFrame(raf);
      resizeObserver?.disconnect();
      window.removeEventListener("resize", scheduleSync);
      document.removeEventListener("pointerover", prepare, true);
      document.removeEventListener("focusin", prepare, true);
      menu?.style.removeProperty("top");
    };
  }, []);
}
