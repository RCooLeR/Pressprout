import {createApp} from "vue";
import {collectionTools} from "./collection-tools";
import type {CollectionEntry, CollectionLabels} from "./collection-tools";

const root = document.querySelector<HTMLElement>("[data-atlas-collection]");
const mount = root?.querySelector<HTMLElement>("[data-atlas-controls]");
const list = root?.querySelector<HTMLElement>("[data-atlas-list]");

if (root && mount && list && !mount.dataset.ready) {
  const nodes = Array.from(list.children);
  // Leave oversized or unexpected markup completely native, without partial filtering.
  if (
    nodes.length > 0 &&
    nodes.length <= 200 &&
    nodes.every(node => node instanceof HTMLElement && node.matches("[data-atlas-entry]"))
  ) {
    const entries: CollectionEntry[] = [];
    for (const [index, node] of (nodes as HTMLElement[]).entries()) {
      const link = node.querySelector<HTMLAnchorElement>("h2 a");
      const href = link?.getAttribute("href");
      if (!href || href.startsWith("#") || !URL.canParse(href, location.href)) {
        break;
      }
      const url = new URL(href, location.href);
      if (!["http:", "https:"].includes(url.protocol) || url.origin !== location.origin) {
        break;
      }
      const title = link?.textContent ?? "";
      const excerpt = node.querySelector("[data-atlas-excerpt]")?.textContent ?? "";
      const rawDate = node.querySelector("time")?.getAttribute("datetime");
      const timestamp = rawDate ? Date.parse(rawDate) : NaN;
      entries.push({
        node,
        title,
        text: `${title} ${excerpt}`,
        timestamp: Number.isFinite(timestamp) ? timestamp : null,
        index,
      });
    }

    const keys: (keyof CollectionLabels)[] = [
      "title",
      "scope",
      "filter",
      "sort",
      "original",
      "alphabetical",
      "newest",
      "reset",
      "empty",
      "count",
    ];
    const labels = Object.fromEntries(
      keys.map(key => [key, mount.dataset[key] ?? ""]),
    ) as unknown as CollectionLabels;

    if (
      entries.length === nodes.length &&
      keys.every(key => labels[key].length > 0 && labels[key].length <= 300)
    ) {
      createApp(
        collectionTools(entries, list, document.documentElement.lang || "en", labels),
      ).mount(mount);
      mount.dataset.ready = "true";
    }
  }
}
