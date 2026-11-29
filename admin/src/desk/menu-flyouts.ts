// Flyout direction for the admin menu of @rcooler/react-admin. A section's submenu flies out
// beside it, top-aligned; near the bottom of the window that would push its last entries off
// screen, so before a flyout opens (pointer over or focus inside its section) this measures it and
// marks the section data-flyout="up", which _shell.scss aligns to the section's bottom instead.
// A generic fix belongs in AdminMenu itself (extraction candidate); this keeps it in the desk.
import {useEffect} from "react";

const margin = 8;

/** Whether a flyout of the given height fits below the section's top, or fits better above. */
export function flyoutOpensUp(sectionTop: number, sectionBottom: number, flyoutHeight: number, viewportHeight: number) {
  const below = viewportHeight - sectionTop - margin;
  const above = sectionBottom - margin;
  return flyoutHeight > below && above > below;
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

/** Measures each section of the admin menu as its flyout is about to open. */
export function useMenuFlyouts() {
  useEffect(() => {
    const prepare = (event: Event) => {
      if (!(event.target instanceof Element)) return;
      const section = event.target.closest<HTMLElement>("nav.rc-admin-menu .rc-admin-menu-section");
      if (section) place(section);
    };
    document.addEventListener("pointerover", prepare, true);
    document.addEventListener("focusin", prepare, true);
    return () => {
      document.removeEventListener("pointerover", prepare, true);
      document.removeEventListener("focusin", prepare, true);
    };
  }, []);
}
