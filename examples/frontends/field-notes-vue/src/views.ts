import { h } from "vue";
import { link, localPath } from "./api";
import { block } from "./blocks";
import { move } from "./routing";
import type { Reader } from "./useReader";

export function articleView(reader: Reader) {
  const { article, route, site, locale, t, base, changeLanguage } = reader;
  const a = article.value!;
  const w = t.value;
  const l = locale.value;
  const canonical = link(a.canonical_url, base);
  const missing = a.body.incomplete || a.posts_page || !!a.featured_image ||
    Object.keys(a.fields || {}).length > 0 || a.body.format !== "pressprout.public-blocks" ||
    a.body.version !== 1 || a.body.blocks.some(b =>
      !["heading", "paragraph", "rich-text", "blockquote", "list", "image"].includes(b.type));
  return h("article", { class: "article" }, [
    h("button", { class: "back", onClick: () => move(l, "", route.value) },
      `← ${route.value.q ? w.backToSearch : w.back}`),
    h("div", { class: "eyebrow" }, `${site.value?.site_title || w.home} / ${l.toUpperCase()}`),
    h("h1", a.title),
    a.excerpt ? h("p", { class: "dek" }, a.excerpt) : null,
    h("div", { class: "rule" }),
    h("div", { class: "article-body" }, a.body.blocks.map(b => block(b, canonical || base))),
    missing ? h("aside", { class: "callout" }, [
      h("p", w.incomplete), canonical ? h("a", { href: canonical }, `${w.original} ↗`) : null,
    ]) : null,
    a.translations.length ? h("div", { class: "editions" }, [
      h("strong", w.editions),
      ...a.translations.map(edition => {
        const path = localPath(edition.url, base);
        return path ? h("button", { onClick: () => void changeLanguage(edition.locale, path) }, edition.locale.toUpperCase()) : null;
      }),
    ]) : null,
    canonical ? h("a", { class: "original", href: canonical }, `${w.original} ↗`) : null,
  ]);
}

export function storiesView(reader: Reader) {
  const { items, cursor, busy, site, locale, route, t, base, loadMore } = reader;
  const w = t.value;
  const l = locale.value;
  const cards = items.value.map((item, index) => h("article", { class: "card", key: item.id }, [
    h("div", { class: "card-number" }, [String(index + 1).padStart(2, "0"), h("span", "✳")]),
    h("div", { class: "card-content" }, [
      h("p", { class: "card-locale" }, item.locale.toUpperCase()),
      h("h2", [h("button", { onClick: () => {
        const path = localPath(item.canonical_url, base);
        if (path) move(l, path, route.value);
      } }, item.title)]),
      item.excerpt ? h("p", item.excerpt) : null,
    ]),
    h("span", { class: "arrow", "aria-hidden": "true" }, "↗"),
  ]));
  return h("div", [
    h("section", { class: "hero" }, [
      h("div", [
        h("div", { class: "eyebrow" }, `${site.value?.site_title || w.home} / ${l.toUpperCase()}`),
        h("h1", [w.latest, h("span", ".")]),
        h("p", site.value?.tagline || w.intro),
      ]),
      h("div", { class: "hero-symbol", "aria-hidden": "true" }, "✳"),
    ]),
    h("section", { class: "stories", "aria-label": w.latest }, [
      cards.length ? h("div", { class: "grid" }, cards) :
        !cursor.value ? h("p", { class: "notice" }, route.value.q ? w.searchEmpty : w.empty) : null,
      cursor.value ? h("button", { class: "more", disabled: busy.value, onClick: loadMore },
        busy.value ? w.loading : w.more) : null,
    ]),
  ]);
}
