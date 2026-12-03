import { h, type VNodeChild } from "vue";
import { link, localPath } from "./api";
import type { Nav } from "./api";
import { move } from "./routing";

export function navigation(entries: Nav[], base: string, locale: string): VNodeChild {
  return h("ul", entries.map(item => {
    const href = link(item.url, base);
    const path = localPath(item.url, base);
    const label = href ? h("a", {
      href,
      target: item.new_tab ? "_blank" : undefined,
      rel: item.new_tab ? "noopener noreferrer" : item.rel,
      onClick: (event: MouseEvent) => {
        if (path && !item.new_tab && !event.metaKey && !event.ctrlKey && !event.shiftKey && !event.altKey) {
          event.preventDefault();
          move(locale, path);
        }
      },
    }, item.label) : h("span", item.label);
    return h("li", [label, item.children?.length ? navigation(item.children, base, locale) : null]);
  }));
}
