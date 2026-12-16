import { renderToStaticMarkup } from "react-dom/server";
import { api, link, localPath, read } from "./api";
import type { Article, Item, Nav, Page, Site } from "./api";
import { Blocks } from "./Blocks";
import { isRightToLeft, words } from "./locale";
export { origin, PublicAPIError } from "./api";

type Collection = { name: string; kind: string; items: (Item & { sticky?: boolean; featured_image?: unknown; fields?: Record<string, unknown> })[]; choices?: unknown[]; next_cursor?: string; url: string };
type Collections = { content_id: string; collections: Collection[] };
type ServerArticle = Article & { collections_url?: string };
export class ReaderQueryError extends Error {}
export type ServerPage = {
  base: string; locale: string; query: string; navigation: Nav[]; site: Site;
  page?: Page; article?: ServerArticle; collections?: Collections; cacheable: boolean;
};

function queryURL(values: Record<string, string>): string {
  return "/?" + new URLSearchParams(Object.entries(values).filter(([, value]) => value));
}
function articleURL(value: string, base: string): string | undefined {
  const path = localPath(value, base);
  return path ? queryURL({ path }) : link(value, base);
}

// This example re-reads every upstream resource for every HTML request, including
// conditional requests. It never serves a previously stored CMS response.
export async function loadServerPage(base: string, query: string, signal: AbortSignal): Promise<ServerPage> {
  if (query.length > 8192) throw new ReaderQueryError("Invalid reader query");
  const values = new URLSearchParams(query);
  const allowed = new Set(["locale", "path", "q", "type", "after", "software_release", "topic_id", "collection"]);
  for (const key of values.keys()) {
    if (!allowed.has(key) || values.getAll(key).length !== 1 || (key !== "q" && !values.get(key))) throw new ReaderQueryError("Invalid reader query");
  }
  if (values.has("topic_id") && !values.get("software_release")) throw new ReaderQueryError("A topic needs an exact release");
  if (values.has("q") && (values.has("software_release") || values.has("topic_id"))) throw new ReaderQueryError("Release search is not supported");
  if (values.has("path") && ["q", "type", "after", "software_release", "topic_id"].some(key => values.has(key))) throw new ReaderQueryError("Article and list selectors cannot be combined");
  if (values.has("collection") && !values.has("path")) throw new ReaderQueryError("A collection needs its article");
  let cacheable = true;
  const get = <T,>(path: string) => read<T>(base, path, signal, { followCanonical: true, observe: response => {
    const policy = (response.headers.get("Cache-Control") || "").toLowerCase().split(",").map(part => part.trim());
    if (!policy.includes("no-cache") || policy.some(part => /^(private|no-store)(=|$)/.test(part))) cacheable = false;
  } });
  let article: ServerArticle | undefined;
  let page: Page | undefined;
  let collections: Collections | undefined;
  let locale = values.get("locale") || "en";
  const path = values.get("path");
  if (path) {
    if (localPath(path, base) !== path) throw new ReaderQueryError("Invalid article path");
    article = await get<ServerArticle>(api("content/resolve", { path }));
    locale = article.locale;
    if (article.collections_url) {
      const expected = new URL(article.collections_url, base);
      let selected: URL;
      try { selected = new URL(values.get("collection") || article.collections_url, base); } catch { throw new ReaderQueryError("Invalid collection URL"); }
      if (selected.origin !== base || selected.pathname !== "/_pressprout/api/v1/content/collections" ||
          selected.searchParams.get("path") !== expected.searchParams.get("path") || selected.username || selected.password || selected.hash) {
        throw new ReaderQueryError("Invalid collection URL");
      }
      collections = await get<Collections>(selected.href);
      if (collections.content_id !== article.id) throw new Error("Collection does not match its article");
    } else if (values.has("collection")) throw new ReaderQueryError("Article has no collections");
  } else {
    const params: Record<string, string> = { locale, limit: "12" };
    for (const key of ["q", "type", "after", "software_release", "topic_id"]) {
      const value = values.get(key); if (value) params[key] = value;
    }
    page = await get<Page>(api(values.get("q") ? "search" : "content", params));
  }
  const [site, navigation] = await Promise.all([
    get<Site>(api("site", { locale })), get<{ items: Nav[] }>(api("navigation", { locale, location: "primary" })),
  ]);
  return { base, locale, query: values.toString(), site, navigation: navigation.items, cacheable,
    ...(page ? { page } : {}), ...(article ? { article } : {}), ...(collections ? { collections } : {}) };
}

function Navigation({ items, base }: { items: Nav[]; base: string }) {
  return <ul>{items.map((item, index) => {
    const href = item.url ? articleURL(item.url, base) : undefined;
    return <li key={index}>{href ? <a href={href} target={item.new_tab ? "_blank" : undefined} rel={item.new_tab ? "noopener noreferrer" : undefined}>{item.label}</a> : item.label}
      {item.children?.length ? <Navigation items={item.children} base={base} /> : null}</li>;
  })}</ul>;
}
function Cards({ items, base }: { items: Item[]; base: string }) {
  return <div className="grid">{items.map(item => <article className="card" key={item.id}>
    <h2><a href={articleURL(item.canonical_url, base)}>{item.title}</a></h2><p>{item.excerpt}</p>
  </article>)}</div>;
}
function nextURL(query: string, cursor: string): string {
  const params = new URLSearchParams(query); params.set("after", cursor); return "/?" + params;
}
export function renderServerPage(model: ServerPage): string {
  const { article, base, locale, site, page, collections } = model;
  const text = words(locale); const params = new URLSearchParams(model.query);
  const canonical = article ? link(article.canonical_url, base) : undefined;
  const supportedBody = article?.body.format === "pressprout.public-blocks" && article.body.version === 1;
  const incomplete = article && (!supportedBody || article.body.incomplete || Object.keys(article.fields).length > 0 || article.featured_image ||
    article.posts_page && !collections?.collections.some(collection => collection.kind === "posts") ||
    collections?.collections.some(collection => collection.choices?.length || collection.items.some(item => item.sticky || item.featured_image || Object.keys(item.fields || {}).length)) ||
    supportedBody && article.body.blocks.some(block => !["heading", "paragraph", "rich-text", "blockquote", "list", "image"].includes(block.type)));
  return "<!doctype html>" + renderToStaticMarkup(<html lang={locale} dir={isRightToLeft(locale) ? "rtl" : "ltr"}>
    <head><meta charSet="utf-8" /><meta name="viewport" content="width=device-width,initial-scale=1" />
      <meta name="robots" content="noindex" /><title>{(article ? article.title + " · " : "") + (site.site_title || text.home)}</title>
      {canonical && <link rel="canonical" href={canonical} />}<link rel="stylesheet" href="/reader.css" /></head>
    <body><a className="skip" href="#main">Skip to content</a><div className="shell">
      <header><a href={queryURL({ locale })}>{site.site_title || text.home}</a><p>{site.tagline}</p>
        <nav aria-label={text.navigation}><Navigation items={model.navigation} base={base} /></nav></header>
      <main id="main">{article ? <article>
        <h1>{article.title}</h1><p>{article.excerpt}</p>
        {article.translations.length > 0 && <nav aria-label={text.editions}>{article.translations.map(item => <a key={item.locale} href={articleURL(item.url, base)} hrefLang={item.locale}>{item.locale} </a>)}</nav>}
        {supportedBody && <Blocks blocks={article.body.blocks} base={base} />}
        {collections?.collections.map(collection => <section key={collection.name} aria-label={collection.name}>
          <h2>{collection.name}</h2><Cards items={collection.items} base={base} />
          {collection.next_cursor && <a href={queryURL({ path: params.get("path") || "", collection: (() => { const next = new URL(collection.url, base); next.searchParams.set("after", collection.next_cursor!); return next.href; })() })}>{text.more}</a>}
        </section>)}
        {incomplete && <p>{text.incomplete}</p>}{canonical && <p><a href={canonical}>{text.original}</a></p>}
      </article> : <>
        <h1>{params.get("q") ? text.search : text.latest}</h1>
        <form method="get" role="search"><input type="hidden" name="locale" value={locale} />
          {params.get("type") && <label><input type="checkbox" name="type" value={params.get("type")!} defaultChecked /> {params.get("type")}</label>}
          <label>{text.search}<input name="q" defaultValue={params.get("q") || ""} maxLength={512} /></label><button>{text.searchSubmit}</button></form>
        {params.get("software_release") && <p>Release: {params.get("software_release")}</p>}
        <Cards items={page?.items || []} base={base} />{!page?.items.length && !page?.next_cursor && <p>{params.get("q") ? text.searchEmpty : text.empty}</p>}
        {page?.next_cursor && <a href={nextURL(model.query, page.next_cursor)}>{text.more}</a>}
      </>}</main></div></body>
  </html>);
}
