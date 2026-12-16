// src/Server.tsx
import { renderToStaticMarkup } from "react-dom/server";

// src/api.ts
function origin(value) {
  if (!value) throw new Error("Missing public origin");
  const u = new URL(value);
  if (!["http:", "https:"].includes(u.protocol) || u.username || u.password || u.pathname !== "/" || u.search || u.hash) throw new Error("Invalid public origin");
  return u.origin;
}
function link(value, base) {
  if (!value) return void 0;
  try {
    const u = new URL(value, base);
    if (!["http:", "https:"].includes(u.protocol) || u.username || u.password) {
      return void 0;
    }
    return u.href;
  } catch {
    return void 0;
  }
}
function localPath(value, base) {
  const safe = link(value, base);
  if (!safe) return void 0;
  const u = new URL(safe);
  if (u.origin !== base || u.search || u.hash) return void 0;
  return u.pathname;
}
async function read(base, path, signal, options) {
  let u = new URL(path, base);
  const initialPath = u.pathname;
  for (let redirects = 0; ; redirects++) {
    if (u.origin !== base || u.username || u.password || u.hash || !u.pathname.startsWith("/_pressprout/api/v1/")) {
      throw new Error("Invalid API URL");
    }
    const response = await fetch(u, {
      credentials: "omit",
      redirect: options?.followCanonical ? "manual" : "error",
      signal
    });
    if (options?.followCanonical && [301, 302, 307, 308].includes(response.status)) {
      const location = response.headers.get("Location");
      await response.body?.cancel();
      if (!location || redirects >= 3) throw new Error("Invalid canonical redirect");
      u = new URL(location, u);
      if (u.pathname !== initialPath || !["/_pressprout/api/v1/content/resolve", "/_pressprout/api/v1/content/collections"].includes(initialPath)) {
        throw new Error("Invalid canonical redirect");
      }
      continue;
    }
    if (!response.ok) {
      await response.body?.cancel();
      throw new PublicAPIError(response.status);
    }
    options?.observe?.(response);
    if (!options) return await response.json();
    const reader = response.body?.getReader();
    if (!reader) throw new Error("Missing public JSON body");
    const chunks = [];
    let size = 0;
    for (; ; ) {
      const { done, value } = await reader.read();
      if (done) break;
      size += value.byteLength;
      if (size > 16 * 1024 * 1024) {
        await reader.cancel();
        throw new Error("Public JSON response too large");
      }
      chunks.push(value);
    }
    const body = new Uint8Array(size);
    let offset = 0;
    for (const chunk of chunks) {
      body.set(chunk, offset);
      offset += chunk.byteLength;
    }
    return JSON.parse(new TextDecoder().decode(body));
  }
}
function api(path, params) {
  return `/_pressprout/api/v1/${path}?${new URLSearchParams(params)}`;
}
var PublicAPIError = class extends Error {
  status;
  constructor(status) {
    super(`HTTP ${status}`);
    this.status = status;
  }
};

// src/Blocks.tsx
import { Fragment, jsx, jsxs } from "react/jsx-runtime";
function Runs({ runs, base }) {
  return /* @__PURE__ */ jsx(Fragment, { children: runs.map((r, i) => {
    let node = r.text;
    if (r.code) node = /* @__PURE__ */ jsx("code", { children: node });
    if (r.bold) node = /* @__PURE__ */ jsx("strong", { children: node });
    if (r.italic) node = /* @__PURE__ */ jsx("em", { children: node });
    if (r.strike) node = /* @__PURE__ */ jsx("s", { children: node });
    if (r.superscript) node = /* @__PURE__ */ jsx("sup", { children: node });
    if (r.subscript) node = /* @__PURE__ */ jsx("sub", { children: node });
    const href = link(r.href, base);
    if (href) {
      node = /* @__PURE__ */ jsx(
        "a",
        {
          href,
          target: r.target === "_blank" ? "_blank" : void 0,
          rel: r.target === "_blank" ? "noopener noreferrer" : void 0,
          children: node
        }
      );
    }
    return /* @__PURE__ */ jsxs("span", { children: [
      node,
      r.break && /* @__PURE__ */ jsx("br", {})
    ] }, i);
  }) });
}
function ListView({ list, base }) {
  const items = list.items.map((item, i) => /* @__PURE__ */ jsxs("li", { children: [
    /* @__PURE__ */ jsx(Runs, { runs: item.runs, base }),
    item.list && /* @__PURE__ */ jsx(ListView, { list: item.list, base })
  ] }, i));
  return list.ordered ? /* @__PURE__ */ jsx("ol", { start: list.start, reversed: list.reversed, type: list.type, children: items }) : /* @__PURE__ */ jsx("ul", { children: items });
}
function Blocks({ blocks, base }) {
  return /* @__PURE__ */ jsx(Fragment, { children: blocks.map((b, i) => {
    if (b.type === "heading") {
      const level = Math.min(6, Math.max(2, b.level || 2));
      if (level === 2) {
        return /* @__PURE__ */ jsx("h2", { children: b.paragraphs?.[0] ? /* @__PURE__ */ jsx(Runs, { runs: b.paragraphs[0], base }) : b.text }, i);
      }
      if (level === 3) {
        return /* @__PURE__ */ jsx("h3", { children: b.paragraphs?.[0] ? /* @__PURE__ */ jsx(Runs, { runs: b.paragraphs[0], base }) : b.text }, i);
      }
      if (level === 4) {
        return /* @__PURE__ */ jsx("h4", { children: b.paragraphs?.[0] ? /* @__PURE__ */ jsx(Runs, { runs: b.paragraphs[0], base }) : b.text }, i);
      }
      if (level === 5) {
        return /* @__PURE__ */ jsx("h5", { children: b.paragraphs?.[0] ? /* @__PURE__ */ jsx(Runs, { runs: b.paragraphs[0], base }) : b.text }, i);
      }
      return /* @__PURE__ */ jsx("h6", { children: b.paragraphs?.[0] ? /* @__PURE__ */ jsx(Runs, { runs: b.paragraphs[0], base }) : b.text }, i);
    }
    if (b.type === "paragraph" || b.type === "rich-text" || b.type === "blockquote") {
      const paragraphs = (b.paragraphs || []).map((p, j) => /* @__PURE__ */ jsx("p", { children: /* @__PURE__ */ jsx(Runs, { runs: p, base }) }, j));
      return b.type === "blockquote" ? /* @__PURE__ */ jsx("blockquote", { children: paragraphs }, i) : /* @__PURE__ */ jsx("div", { children: paragraphs.length ? paragraphs : /* @__PURE__ */ jsx("p", { children: b.text }) }, i);
    }
    if (b.type === "list" && b.list) {
      return /* @__PURE__ */ jsx(ListView, { list: b.list, base }, i);
    }
    if (b.type === "image" && b.image) {
      const src = link(b.image.url, base);
      return src ? /* @__PURE__ */ jsxs("figure", { children: [
        /* @__PURE__ */ jsx(
          "img",
          {
            src,
            width: b.image.width,
            height: b.image.height,
            alt: b.decorative ? "" : b.alt || ""
          }
        ),
        b.caption && /* @__PURE__ */ jsx("figcaption", { children: b.caption })
      ] }, i) : null;
    }
    return null;
  }) });
}

// src/locale.ts
var messages = {
  en: {
    search: "Search stories",
    searchPlaceholder: "Search by keyword",
    searchSubmit: "Search",
    contentType: "Story type",
    allTypes: "All types",
    searchEmpty: "No stories match your search.",
    clearSearch: "Clear search",
    home: "Reading Room",
    latest: "Latest stories",
    intro: "Ideas, stories and perspectives worth your time.",
    language: "Language",
    loading: "Loading stories\u2026",
    empty: "No stories here yet.",
    error: "We couldn\u2019t load this page.",
    retry: "Try again",
    more: "More stories",
    back: "All stories",
    backToSearch: "Back to search results",
    original: "Read on the original site",
    incomplete: "Some parts of this story are available on the original site.",
    editions: "Available languages",
    navigation: "Main navigation"
  },
  uk: {
    search: "\u041F\u043E\u0448\u0443\u043A \u0441\u0442\u0430\u0442\u0435\u0439",
    searchPlaceholder: "\u041F\u043E\u0448\u0443\u043A \u0437\u0430 \u043A\u043B\u044E\u0447\u043E\u0432\u0438\u043C \u0441\u043B\u043E\u0432\u043E\u043C",
    searchSubmit: "\u0428\u0443\u043A\u0430\u0442\u0438",
    contentType: "\u0422\u0438\u043F \u0441\u0442\u0430\u0442\u0442\u0456",
    allTypes: "\u0423\u0441\u0456 \u0442\u0438\u043F\u0438",
    searchEmpty: "\u0417\u0430 \u0432\u0430\u0448\u0438\u043C \u0437\u0430\u043F\u0438\u0442\u043E\u043C \u0441\u0442\u0430\u0442\u0435\u0439 \u043D\u0435 \u0437\u043D\u0430\u0439\u0434\u0435\u043D\u043E.",
    clearSearch: "\u041E\u0447\u0438\u0441\u0442\u0438\u0442\u0438 \u043F\u043E\u0448\u0443\u043A",
    home: "\u0427\u0438\u0442\u0430\u043B\u044C\u043D\u044F",
    latest: "\u041D\u043E\u0432\u0456 \u0456\u0441\u0442\u043E\u0440\u0456\u0457",
    intro: "\u0406\u0434\u0435\u0457, \u0456\u0441\u0442\u043E\u0440\u0456\u0457 \u0442\u0430 \u043F\u043E\u0433\u043B\u044F\u0434\u0438, \u0432\u0430\u0440\u0442\u0456 \u0432\u0430\u0448\u043E\u0433\u043E \u0447\u0430\u0441\u0443.",
    language: "\u041C\u043E\u0432\u0430",
    loading: "\u0417\u0430\u0432\u0430\u043D\u0442\u0430\u0436\u0435\u043D\u043D\u044F \u0456\u0441\u0442\u043E\u0440\u0456\u0439\u2026",
    empty: "\u0422\u0443\u0442 \u043F\u043E\u043A\u0438 \u043D\u0435\u043C\u0430\u0454 \u0456\u0441\u0442\u043E\u0440\u0456\u0439.",
    error: "\u041D\u0435 \u0432\u0434\u0430\u043B\u043E\u0441\u044F \u0437\u0430\u0432\u0430\u043D\u0442\u0430\u0436\u0438\u0442\u0438 \u0441\u0442\u043E\u0440\u0456\u043D\u043A\u0443.",
    retry: "\u0421\u043F\u0440\u043E\u0431\u0443\u0432\u0430\u0442\u0438 \u0437\u043D\u043E\u0432\u0443",
    more: "\u0411\u0456\u043B\u044C\u0448\u0435 \u0456\u0441\u0442\u043E\u0440\u0456\u0439",
    back: "\u0423\u0441\u0456 \u0456\u0441\u0442\u043E\u0440\u0456\u0457",
    backToSearch: "\u041F\u043E\u0432\u0435\u0440\u043D\u0443\u0442\u0438\u0441\u044F \u0434\u043E \u0440\u0435\u0437\u0443\u043B\u044C\u0442\u0430\u0442\u0456\u0432 \u043F\u043E\u0448\u0443\u043A\u0443",
    original: "\u0427\u0438\u0442\u0430\u0442\u0438 \u043D\u0430 \u043E\u0440\u0438\u0433\u0456\u043D\u0430\u043B\u044C\u043D\u043E\u043C\u0443 \u0441\u0430\u0439\u0442\u0456",
    incomplete: "\u0414\u0435\u044F\u043A\u0456 \u0447\u0430\u0441\u0442\u0438\u043D\u0438 \u0446\u0456\u0454\u0457 \u0456\u0441\u0442\u043E\u0440\u0456\u0457 \u0434\u043E\u0441\u0442\u0443\u043F\u043D\u0456 \u043D\u0430 \u043E\u0440\u0438\u0433\u0456\u043D\u0430\u043B\u044C\u043D\u043E\u043C\u0443 \u0441\u0430\u0439\u0442\u0456.",
    editions: "\u0414\u043E\u0441\u0442\u0443\u043F\u043D\u0456 \u043C\u043E\u0432\u0438",
    navigation: "\u0413\u043E\u043B\u043E\u0432\u043D\u0430 \u043D\u0430\u0432\u0456\u0433\u0430\u0446\u0456\u044F"
  },
  ar: {
    search: "\u0627\u0644\u0628\u062D\u062B \u0639\u0646 \u0627\u0644\u0645\u0642\u0627\u0644\u0627\u062A",
    searchPlaceholder: "\u0627\u0628\u062D\u062B \u0628\u0643\u0644\u0645\u0629 \u0645\u0641\u062A\u0627\u062D\u064A\u0629",
    searchSubmit: "\u0628\u062D\u062B",
    contentType: "\u0646\u0648\u0639 \u0627\u0644\u0645\u0642\u0627\u0644\u0629",
    allTypes: "\u062C\u0645\u064A\u0639 \u0627\u0644\u0623\u0646\u0648\u0627\u0639",
    searchEmpty: "\u0644\u0627 \u062A\u0648\u062C\u062F \u0645\u0642\u0627\u0644\u0627\u062A \u062A\u0637\u0627\u0628\u0642 \u0628\u062D\u062B\u0643.",
    clearSearch: "\u0645\u0633\u062D \u0627\u0644\u0628\u062D\u062B",
    home: "\u063A\u0631\u0641\u0629 \u0627\u0644\u0642\u0631\u0627\u0621\u0629",
    latest: "\u0623\u062D\u062F\u062B \u0627\u0644\u0642\u0635\u0635",
    intro: "\u0623\u0641\u0643\u0627\u0631 \u0648\u0642\u0635\u0635 \u0648\u0648\u062C\u0647\u0627\u062A \u0646\u0638\u0631 \u062A\u0633\u062A\u062D\u0642 \u0648\u0642\u062A\u0643.",
    language: "\u0627\u0644\u0644\u063A\u0629",
    loading: "\u062C\u0627\u0631\u064D \u062A\u062D\u0645\u064A\u0644 \u0627\u0644\u0642\u0635\u0635\u2026",
    empty: "\u0644\u0627 \u062A\u0648\u062C\u062F \u0642\u0635\u0635 \u0647\u0646\u0627 \u0628\u0639\u062F.",
    error: "\u062A\u0639\u0630\u0631 \u062A\u062D\u0645\u064A\u0644 \u0647\u0630\u0647 \u0627\u0644\u0635\u0641\u062D\u0629.",
    retry: "\u062D\u0627\u0648\u0644 \u0645\u062C\u062F\u062F\u064B\u0627",
    more: "\u0627\u0644\u0645\u0632\u064A\u062F \u0645\u0646 \u0627\u0644\u0642\u0635\u0635",
    back: "\u0643\u0644 \u0627\u0644\u0642\u0635\u0635",
    backToSearch: "\u0627\u0644\u0639\u0648\u062F\u0629 \u0625\u0644\u0649 \u0646\u062A\u0627\u0626\u062C \u0627\u0644\u0628\u062D\u062B",
    original: "\u0627\u0642\u0631\u0623 \u0639\u0644\u0649 \u0627\u0644\u0645\u0648\u0642\u0639 \u0627\u0644\u0623\u0635\u0644\u064A",
    incomplete: "\u062A\u062A\u0648\u0641\u0631 \u0628\u0639\u0636 \u0623\u062C\u0632\u0627\u0621 \u0647\u0630\u0647 \u0627\u0644\u0642\u0635\u0629 \u0639\u0644\u0649 \u0627\u0644\u0645\u0648\u0642\u0639 \u0627\u0644\u0623\u0635\u0644\u064A.",
    editions: "\u0627\u0644\u0644\u063A\u0627\u062A \u0627\u0644\u0645\u062A\u0627\u062D\u0629",
    navigation: "\u0627\u0644\u062A\u0646\u0642\u0644 \u0627\u0644\u0631\u0626\u064A\u0633\u064A"
  }
};
function words(locale) {
  return messages[locale.split("-")[0]?.toLowerCase() || ""] || messages.en;
}
function isRightToLeft(locale) {
  const parts = locale.split("-");
  const script = parts.slice(1).find((part) => /^[A-Za-z]{4}$/.test(part))?.toLowerCase();
  if (script) {
    return (/* @__PURE__ */ new Set(["arab", "hebr", "syrc", "thaa", "nkoo", "adlm", "rohg"])).has(script);
  }
  return (/* @__PURE__ */ new Set(["ar", "fa", "he", "ur", "ps", "dv"])).has(
    parts[0]?.toLowerCase() || ""
  );
}

// src/Server.tsx
import { Fragment as Fragment2, jsx as jsx2, jsxs as jsxs2 } from "react/jsx-runtime";
var ReaderQueryError = class extends Error {
};
function queryURL(values) {
  return "/?" + new URLSearchParams(Object.entries(values).filter(([, value]) => value));
}
function articleURL(value, base) {
  const path = localPath(value, base);
  return path ? queryURL({ path }) : link(value, base);
}
async function loadServerPage(base, query, signal) {
  if (query.length > 8192) throw new ReaderQueryError("Invalid reader query");
  const values = new URLSearchParams(query);
  const allowed = /* @__PURE__ */ new Set(["locale", "path", "q", "type", "after", "software_release", "topic_id", "collection"]);
  for (const key of values.keys()) {
    if (!allowed.has(key) || values.getAll(key).length !== 1 || key !== "q" && !values.get(key)) throw new ReaderQueryError("Invalid reader query");
  }
  if (values.has("topic_id") && !values.get("software_release")) throw new ReaderQueryError("A topic needs an exact release");
  if (values.has("q") && (values.has("software_release") || values.has("topic_id"))) throw new ReaderQueryError("Release search is not supported");
  if (values.has("path") && ["q", "type", "after", "software_release", "topic_id"].some((key) => values.has(key))) throw new ReaderQueryError("Article and list selectors cannot be combined");
  if (values.has("collection") && !values.has("path")) throw new ReaderQueryError("A collection needs its article");
  let cacheable = true;
  const get = (path2) => read(base, path2, signal, { followCanonical: true, observe: (response) => {
    const policy = (response.headers.get("Cache-Control") || "").toLowerCase().split(",").map((part) => part.trim());
    if (!policy.includes("no-cache") || policy.some((part) => /^(private|no-store)(=|$)/.test(part))) cacheable = false;
  } });
  let article;
  let page;
  let collections;
  let locale = values.get("locale") || "en";
  const path = values.get("path");
  if (path) {
    if (localPath(path, base) !== path) throw new ReaderQueryError("Invalid article path");
    article = await get(api("content/resolve", { path }));
    locale = article.locale;
    if (article.collections_url) {
      const expected = new URL(article.collections_url, base);
      let selected;
      try {
        selected = new URL(values.get("collection") || article.collections_url, base);
      } catch {
        throw new ReaderQueryError("Invalid collection URL");
      }
      if (selected.origin !== base || selected.pathname !== "/_pressprout/api/v1/content/collections" || selected.searchParams.get("path") !== expected.searchParams.get("path") || selected.username || selected.password || selected.hash) {
        throw new ReaderQueryError("Invalid collection URL");
      }
      collections = await get(selected.href);
      if (collections.content_id !== article.id) throw new Error("Collection does not match its article");
    } else if (values.has("collection")) throw new ReaderQueryError("Article has no collections");
  } else {
    const params = { locale, limit: "12" };
    for (const key of ["q", "type", "after", "software_release", "topic_id"]) {
      const value = values.get(key);
      if (value) params[key] = value;
    }
    page = await get(api(values.get("q") ? "search" : "content", params));
  }
  const [site, navigation] = await Promise.all([
    get(api("site", { locale })),
    get(api("navigation", { locale, location: "primary" }))
  ]);
  return {
    base,
    locale,
    query: values.toString(),
    site,
    navigation: navigation.items,
    cacheable,
    ...page ? { page } : {},
    ...article ? { article } : {},
    ...collections ? { collections } : {}
  };
}
function Navigation({ items, base }) {
  return /* @__PURE__ */ jsx2("ul", { children: items.map((item, index) => {
    const href = item.url ? articleURL(item.url, base) : void 0;
    return /* @__PURE__ */ jsxs2("li", { children: [
      href ? /* @__PURE__ */ jsx2("a", { href, target: item.new_tab ? "_blank" : void 0, rel: item.new_tab ? "noopener noreferrer" : void 0, children: item.label }) : item.label,
      item.children?.length ? /* @__PURE__ */ jsx2(Navigation, { items: item.children, base }) : null
    ] }, index);
  }) });
}
function Cards({ items, base }) {
  return /* @__PURE__ */ jsx2("div", { className: "grid", children: items.map((item) => /* @__PURE__ */ jsxs2("article", { className: "card", children: [
    /* @__PURE__ */ jsx2("h2", { children: /* @__PURE__ */ jsx2("a", { href: articleURL(item.canonical_url, base), children: item.title }) }),
    /* @__PURE__ */ jsx2("p", { children: item.excerpt })
  ] }, item.id)) });
}
function nextURL(query, cursor) {
  const params = new URLSearchParams(query);
  params.set("after", cursor);
  return "/?" + params;
}
function renderServerPage(model) {
  const { article, base, locale, site, page, collections } = model;
  const text = words(locale);
  const params = new URLSearchParams(model.query);
  const canonical = article ? link(article.canonical_url, base) : void 0;
  const supportedBody = article?.body.format === "pressprout.public-blocks" && article.body.version === 1;
  const incomplete = article && (!supportedBody || article.body.incomplete || Object.keys(article.fields).length > 0 || article.featured_image || article.posts_page && !collections?.collections.some((collection) => collection.kind === "posts") || collections?.collections.some((collection) => collection.choices?.length || collection.items.some((item) => item.sticky || item.featured_image || Object.keys(item.fields || {}).length)) || supportedBody && article.body.blocks.some((block) => !["heading", "paragraph", "rich-text", "blockquote", "list", "image"].includes(block.type)));
  return "<!doctype html>" + renderToStaticMarkup(/* @__PURE__ */ jsxs2("html", { lang: locale, dir: isRightToLeft(locale) ? "rtl" : "ltr", children: [
    /* @__PURE__ */ jsxs2("head", { children: [
      /* @__PURE__ */ jsx2("meta", { charSet: "utf-8" }),
      /* @__PURE__ */ jsx2("meta", { name: "viewport", content: "width=device-width,initial-scale=1" }),
      /* @__PURE__ */ jsx2("meta", { name: "robots", content: "noindex" }),
      /* @__PURE__ */ jsx2("title", { children: (article ? article.title + " \xB7 " : "") + (site.site_title || text.home) }),
      canonical && /* @__PURE__ */ jsx2("link", { rel: "canonical", href: canonical }),
      /* @__PURE__ */ jsx2("link", { rel: "stylesheet", href: "/reader.css" })
    ] }),
    /* @__PURE__ */ jsxs2("body", { children: [
      /* @__PURE__ */ jsx2("a", { className: "skip", href: "#main", children: "Skip to content" }),
      /* @__PURE__ */ jsxs2("div", { className: "shell", children: [
        /* @__PURE__ */ jsxs2("header", { children: [
          /* @__PURE__ */ jsx2("a", { href: queryURL({ locale }), children: site.site_title || text.home }),
          /* @__PURE__ */ jsx2("p", { children: site.tagline }),
          /* @__PURE__ */ jsx2("nav", { "aria-label": text.navigation, children: /* @__PURE__ */ jsx2(Navigation, { items: model.navigation, base }) })
        ] }),
        /* @__PURE__ */ jsx2("main", { id: "main", children: article ? /* @__PURE__ */ jsxs2("article", { children: [
          /* @__PURE__ */ jsx2("h1", { children: article.title }),
          /* @__PURE__ */ jsx2("p", { children: article.excerpt }),
          article.translations.length > 0 && /* @__PURE__ */ jsx2("nav", { "aria-label": text.editions, children: article.translations.map((item) => /* @__PURE__ */ jsxs2("a", { href: articleURL(item.url, base), hrefLang: item.locale, children: [
            item.locale,
            " "
          ] }, item.locale)) }),
          supportedBody && /* @__PURE__ */ jsx2(Blocks, { blocks: article.body.blocks, base }),
          collections?.collections.map((collection) => /* @__PURE__ */ jsxs2("section", { "aria-label": collection.name, children: [
            /* @__PURE__ */ jsx2("h2", { children: collection.name }),
            /* @__PURE__ */ jsx2(Cards, { items: collection.items, base }),
            collection.next_cursor && /* @__PURE__ */ jsx2("a", { href: queryURL({ path: params.get("path") || "", collection: (() => {
              const next = new URL(collection.url, base);
              next.searchParams.set("after", collection.next_cursor);
              return next.href;
            })() }), children: text.more })
          ] }, collection.name)),
          incomplete && /* @__PURE__ */ jsx2("p", { children: text.incomplete }),
          canonical && /* @__PURE__ */ jsx2("p", { children: /* @__PURE__ */ jsx2("a", { href: canonical, children: text.original }) })
        ] }) : /* @__PURE__ */ jsxs2(Fragment2, { children: [
          /* @__PURE__ */ jsx2("h1", { children: params.get("q") ? text.search : text.latest }),
          /* @__PURE__ */ jsxs2("form", { method: "get", role: "search", children: [
            /* @__PURE__ */ jsx2("input", { type: "hidden", name: "locale", value: locale }),
            params.get("type") && /* @__PURE__ */ jsxs2("label", { children: [
              /* @__PURE__ */ jsx2("input", { type: "checkbox", name: "type", value: params.get("type"), defaultChecked: true }),
              " ",
              params.get("type")
            ] }),
            /* @__PURE__ */ jsxs2("label", { children: [
              text.search,
              /* @__PURE__ */ jsx2("input", { name: "q", defaultValue: params.get("q") || "", maxLength: 512 })
            ] }),
            /* @__PURE__ */ jsx2("button", { children: text.searchSubmit })
          ] }),
          params.get("software_release") && /* @__PURE__ */ jsxs2("p", { children: [
            "Release: ",
            params.get("software_release")
          ] }),
          /* @__PURE__ */ jsx2(Cards, { items: page?.items || [], base }),
          !page?.items.length && !page?.next_cursor && /* @__PURE__ */ jsx2("p", { children: params.get("q") ? text.searchEmpty : text.empty }),
          page?.next_cursor && /* @__PURE__ */ jsx2("a", { href: nextURL(model.query, page.next_cursor), children: text.more })
        ] }) })
      ] })
    ] })
  ] }));
}
export {
  PublicAPIError,
  ReaderQueryError,
  loadServerPage,
  origin,
  renderServerPage
};
