import { h, type VNodeChild } from "vue";
import { link } from "./api";
import type { Block, List, Run } from "./api";

// Build nodes from the structured public format; never inject returned HTML.
function runs(items: Run[], base: string): VNodeChild[] {
  return items.map(run => {
    let node: VNodeChild = run.text;
    const marks = [
      [run.code, "code"], [run.bold, "strong"], [run.italic, "em"],
      [run.strike, "s"], [run.superscript, "sup"], [run.subscript, "sub"],
    ] as const;
    for (const [enabled, tag] of marks) if (enabled) node = h(tag, node);
    const href = link(run.href, base);
    if (href) {
      node = h("a", { href, target: run.target === "_blank" ? "_blank" : undefined,
        rel: run.target === "_blank" ? "noopener noreferrer" : undefined }, node);
    }
    return h("span", [node, run.break ? h("br") : null]);
  });
}
function list(value: List, base: string): VNodeChild {
  return h(value.ordered ? "ol" : "ul", {
    start: value.start, reversed: value.reversed, type: value.type,
  }, value.items.map(item => h("li", [
    runs(item.runs, base), item.list ? list(item.list, base) : null,
  ])));
}
export function block(value: Block, base: string): VNodeChild {
  if (value.type === "heading") {
    const level = Math.min(6, Math.max(2, value.level || 2));
    return h(`h${level}`, value.paragraphs?.[0] ? runs(value.paragraphs[0], base) : value.text);
  }
  if (["paragraph", "rich-text", "blockquote"].includes(value.type)) {
    const paragraphs = value.paragraphs?.length
      ? value.paragraphs.map(paragraph => h("p", runs(paragraph, base)))
      : [h("p", value.text)];
    return h(value.type === "blockquote" ? "blockquote" : "div", paragraphs);
  }
  if (value.type === "list" && value.list) return list(value.list, base);
  if (value.type === "image" && value.image) {
    const src = link(value.image.url, base);
    return src ? h("figure", [
      h("img", { src, width: value.image.width, height: value.image.height,
        alt: value.decorative ? "" : value.alt || "" }),
      value.caption ? h("figcaption", value.caption) : null,
    ]) : null;
  }
  return null;
}
