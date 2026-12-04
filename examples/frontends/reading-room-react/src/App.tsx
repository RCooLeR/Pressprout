import { useEffect, useRef, useState } from "react";
import { api, contentPath, link, localPath, origin, publicTypes, read } from "./api";
import type { Article, ContentType, Item, Nav, Page, Site } from "./api";
import { Blocks } from "./Blocks";
import { isRightToLeft, words } from "./locale";
import { NavLinks } from "./Navigation";
import { DiscussionPanel, PublicFormPanel } from "./VisitorPanels";
import type { VisitorDrafts } from "./VisitorPanels";
import { current, move } from "./routing";

export default function App() {
  const [route, setRoute] = useState(current),
    [locales, setLocales] = useState<string[]>([]),
    [defaultLocale, setDefault] = useState(""),
    [site, setSite] = useState<Site | null>(null),
    [nav, setNav] = useState<Nav[]>([]),
    [items, setItems] = useState<Item[]>([]),
    [types, setTypes] = useState<ContentType[]>([]),
    [query, setQuery] = useState(route.q),
    [selectedType, setSelectedType] = useState(route.type),
    [cursor, setCursor] = useState(""),
    [article, setArticle] = useState<Article | null>(null),
    [status, setStatus] = useState<"loading" | "ready" | "error">("loading"),
    [moreBusy, setMoreBusy] = useState(false),
    [retry, setRetry] = useState(0);
  const visitorDrafts = useRef<VisitorDrafts>(new Map());
  const generation = useRef(0);
  const moreController = useRef<AbortController | null>(null);
  const languageController = useRef<AbortController | null>(null);
  let base = "";
  try {
    base = origin(window.PRESSPROUT_PUBLIC_ORIGIN);
  } catch { /* display the normal error state */ }
  const locale = route.locale || defaultLocale;
  const t = words(locale);
  const isRTL = isRightToLeft(locale);
  useEffect(() => {
    const onPop = () => {
      languageController.current?.abort();
      setRoute(current());
    };
    addEventListener("popstate", onPop);
    return () => {
      languageController.current?.abort();
      removeEventListener("popstate", onPop);
    };
  }, []);
  useEffect(() => { setQuery(route.q); setSelectedType(route.type); }, [route.q, route.type]);
  useEffect(() => {
    const c = new AbortController();
    if (!base) {
      setStatus("error");
      return;
    }
    read<{ default_locale: string; locales: string[] }>(
      base,
      "/_pressprout/api/v1/locales",
      c.signal,
    ).then((data) => {
      setLocales(data.locales);
      setDefault(data.default_locale);
    }).catch((e) => {
      if (e.name !== "AbortError") setStatus("error");
    });
    return () => c.abort();
  }, [base, retry]);
  useEffect(() => {
    if (!base || !locale || !locales.length) return;
    const c = new AbortController();
    const seq = ++generation.current;
    setStatus("loading");
    moreController.current?.abort();
    languageController.current?.abort();
    setMoreBusy(false);
    setArticle(null);
    setSite(null);
    setNav([]);
    setItems([]);
    setCursor("");
    if (!locales.includes(locale)) {
      setStatus("error");
      return () => c.abort();
    }
    const list = read<Page>(
      base,
      contentPath(locale, route.q, route.type),
      c.signal,
    );
    const detail = route.path
      ? read<Article>(
        base,
        api("content/resolve", { path: route.path }),
        c.signal,
      )
      : Promise.resolve(null);
    Promise.all([
      read<Site>(base, api("site", { locale }), c.signal),
      read<{ items: Nav[] }>(
        base,
        api("navigation", { locale, location: "primary" }),
        c.signal,
      ),
      list,
      detail,
      publicTypes(base, locale, c.signal),
    ]).then(([s, n, p, a, availableTypes]) => {
      if (seq !== generation.current) return;
      if (a && a.locale !== locale) throw new Error("Locale mismatch");
      setSite(s);
      setNav(n.items);
      setItems(p.items);
      setTypes(availableTypes);
      setCursor(p.next_cursor || "");
      setArticle(a);
      setStatus("ready");
    }).catch((e) => {
      if (e.name !== "AbortError" && seq === generation.current) {
        setStatus("error");
      }
    });
    return () => {
      c.abort();
      moreController.current?.abort();
      generation.current++;
    };
  }, [base, locale, locales, route.path, route.q, route.type, retry]);
  useEffect(() => {
    document.documentElement.lang = locale || "en";
    document.documentElement.dir = isRTL ? "rtl" : "ltr";
  }, [locale, isRTL]);
  async function loadMore() {
    if (!cursor || moreBusy) return;
    const seq = generation.current;
    const controller = new AbortController();
    moreController.current = controller;
    setMoreBusy(true);
    try {
      const page = await read<Page>(
        base,
        contentPath(locale, route.q, route.type, cursor),
        controller.signal,
      );
      if (seq === generation.current) {
        setItems((old) => [...old, ...page.items]);
        setCursor(page.next_cursor || "");
      }
    } catch {
      if (seq === generation.current) setStatus("error");
    } finally {
      if (seq === generation.current) setMoreBusy(false);
      if (moreController.current === controller) moreController.current = null;
    }
  }
  async function changeLanguage(selected: string, path = "") {
    languageController.current?.abort();
    if (!route.q || !route.type) { move(selected, path, route); return; }
    const controller = new AbortController();
    languageController.current = controller;
    try {
      const available = await publicTypes(base, selected, controller.signal);
      if (controller.signal.aborted) return;
      move(selected, path, { q: route.q, type: available.some((x) => x.selector === route.type) ? route.type : "" });
    } catch (e) {
      if (!controller.signal.aborted) setStatus("error");
    }
  }
  const missing = article &&
    (article.body.incomplete || article.posts_page ||
      !!article.featured_image ||
      Object.keys(article.fields || {}).length > 0 ||
      article.body.format !== "pressprout.public-blocks" ||
      article.body.version !== 1 ||
      article.body.blocks.some((b) =>
        !["heading", "paragraph", "rich-text", "blockquote", "list", "image"]
          .includes(b.type)
      ));
  return (
    <div className="shell">
      <a className="skip" href="#main">{t.latest}</a>
      <header className="masthead">
        <div className="brand">
          <button
            onClick={() => move(locale)}
            className="brandmark"
            aria-label={t.home}
          >
            ◒
          </button>
          <div>
            <button className="brandname" onClick={() => move(locale)}>
              {site?.site_title || t.home}
            </button>
            <span>{site?.tagline || t.intro}</span>
          </div>
        </div>
        <div className="header-right">
          <label htmlFor="language">{t.language}</label>
          <select
            id="language"
            value={locale}
            onChange={(e) => {
              const selected = e.target.value;
              const target = article?.translations.find((x) =>
                x.locale === selected
              );
              void changeLanguage(selected, target ? localPath(target.url, base) || "" : "");
            }}
          >
            {locales.map((l) => (
              <option key={l} value={l}>{l.toUpperCase()}</option>
            ))}
          </select>
        </div>
      </header>
      <nav className="topnav" aria-label={t.navigation}>
        <button onClick={() => move(locale)}>{t.latest}</button>
        <NavLinks items={nav} base={base} locale={locale} />
      </nav>
      <main id="main" tabIndex={-1}>
        {!route.path && (
          <form className="search-form" role="search" onSubmit={(e) => {
            e.preventDefault();
            const nextQuery = query.trim();
            const nextType = nextQuery ? selectedType : "";
            if (nextQuery === route.q && nextType === route.type) setRetry((n) => n + 1);
            move(locale, "", { q: nextQuery, type: nextType });
          }}>
            <div className="search-field">
              <label htmlFor="search-query">{t.search}</label>
              <input id="search-query" type="search" value={query} placeholder={t.searchPlaceholder}
                onChange={(e) => setQuery(e.target.value)} />
            </div>
            <div className="search-field">
              <label htmlFor="search-type">{t.contentType}</label>
              <select id="search-type" value={selectedType} onChange={(e) => setSelectedType(e.target.value)}>
                <option value="">{t.allTypes}</option>
                {selectedType && !types.some((x) => x.selector === selectedType) && <option value={selectedType}>{selectedType}</option>}
                {types.map((x) => <option key={x.selector} value={x.selector}>{x.label}</option>)}
              </select>
            </div>
            <button type="submit">{t.searchSubmit}</button>
            {route.q && <button type="button" onClick={() => move(locale)}>{t.clearSearch}</button>}
          </form>
        )}
        {status === "loading"
          ? <p className="notice" role="status">{t.loading}</p>
          : status === "error"
          ? (
            <section className="notice" role="alert">
              <p>{t.error}</p>
              <button onClick={() => setRetry((n) => n + 1)}>{t.retry}</button>
            </section>
          )
          : article
          ? (
            <article className="article">
              <button
                className="back"
                onClick={() => move(locale, "", route)}
              >
                ← {route.q ? t.backToSearch : t.back}
              </button>
              <div className="eyebrow">
                {site?.site_title || t.home} <span>/</span>{" "}
                {locale.toUpperCase()}
              </div>
              <h1>{article.title}</h1>
              {article.excerpt && <p className="dek">{article.excerpt}</p>}
              <div className="rule" />
              <div className="article-body">
                <Blocks
                  blocks={article.body.blocks}
                  base={link(article.canonical_url, base) || base}
                />
              </div>
              {missing && (
                <aside className="callout">
                  <p>{t.incomplete}</p>
                  {link(article.canonical_url, base) && (
                    <a href={link(article.canonical_url, base)}>
                      {t.original} ↗
                    </a>
                  )}
                </aside>
              )}
              {article.translations.length > 0 && (
                <div className="editions">
                  <strong>{t.editions}</strong>
                  {article.translations.map((x) => {
                    const path = localPath(x.url, base);
                    return path
                      ? (
                        <button
                          key={x.locale}
                          onClick={() => void changeLanguage(x.locale, path)}
                        >
                          {x.locale.toUpperCase()}
                        </button>
                      )
                      : null;
                  })}
                </div>
              )}
              <a className="original" href={link(article.canonical_url, base)}>
                {t.original} ↗
              </a>
              <DiscussionPanel key={article.id} base={base} contentID={article.id} drafts={visitorDrafts.current} />
            </article>
          )
          : (
            <>
              <section className="hero">
                <div>
                  <div className="eyebrow">
                    {site?.site_title || t.home} <span>/</span>{" "}
                    {locale.toUpperCase()}
                  </div>
                  <h1>
                    {t.latest}
                    <span>.</span>
                  </h1>
                  <p>{site?.tagline || t.intro}</p>
                </div>
                <div className="hero-symbol" aria-hidden="true">✳</div>
              </section>
              <section className="stories" aria-label={t.latest}>
                {items.length === 0 && !cursor
                  ? <p className="notice">{route.q ? t.searchEmpty : t.empty}</p>
                  : (
                    <div className="grid">
                      {items.map((item, i) => (
                        <article className="card" key={item.id}>
                          <div className="card-number">
                            {String(i + 1).padStart(2, "0")} <span>✳</span>
                          </div>
                          <div className="card-content">
                            <p className="card-locale">
                              {item.locale.toUpperCase()}
                            </p>
                            <h2>
                              <button
                                onClick={() => {
                                  const path = localPath(
                                    item.canonical_url,
                                    base,
                                  );
                                  if (path) {
                                    move(locale, path, route);
                                  }
                                }}
                              >
                                {item.title}
                              </button>
                            </h2>
                            {item.excerpt && <p>{item.excerpt}</p>}
                          </div>
                          <span className="arrow" aria-hidden="true">↗</span>
                        </article>
                      ))}
                    </div>
                  )}
                {cursor && (
                  <button
                    className="more"
                    disabled={moreBusy}
                    onClick={loadMore}
                  >
                    {moreBusy ? t.loading : t.more} <span>↗</span>
                  </button>
                )}
              </section>
            </>
          )}
      </main>
      {base && window.PRESSPROUT_PUBLIC_FORM_KEY && <PublicFormPanel key={base + window.PRESSPROUT_PUBLIC_FORM_KEY} base={base} formKey={window.PRESSPROUT_PUBLIC_FORM_KEY} drafts={visitorDrafts.current} />}
      <footer>
        <span>◒ &nbsp; {site?.site_title || t.home}</span>
        <span>{site?.tagline || t.intro}</span>
      </footer>
    </div>
  );
}
