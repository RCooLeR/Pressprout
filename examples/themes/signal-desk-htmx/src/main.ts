import type {HtmxResponseInfo} from "htmx.org";

const originalPopstate = window.onpopstate;

// The import is a fixed, build-bundled module, never a URL supplied by content.
async function start() {
  const {default: htmx} = await import("htmx.org");
  Object.assign(htmx.config, {
    allowEval: false,
    allowScriptTags: false,
    selfRequestsOnly: true,
    historyEnabled: false,
    historyCacheSize: 0,
    ignoreTitle: true,
    includeIndicatorStyles: false,
    disableSelector: "*",
    disableInheritance: true,
    timeout: 15000,
    allowNestedOobSwaps: false,
    globalViewTransitions: false,
  });

  // This theme has no HTMX history. Preserve ordinary document Back/Forward,
  // including histories left by another application on the same origin.
  const restorePopstate = () => {
    window.onpopstate = originalPopstate;
  };
  if (document.readyState === "complete") {
    restorePopstate();
  } else {
    document.addEventListener("DOMContentLoaded", restorePopstate, {once: true});
  }

  const root = document.querySelector<HTMLElement>("[data-signal-preview]");
  const controls = document.querySelector<HTMLElement>("#preview-controls");
  const status = document.querySelector<HTMLElement>("#preview-status");
  const cancel = document.querySelector<HTMLButtonElement>("#preview-cancel");
  const full = document.querySelector<HTMLAnchorElement>("#preview-full");
  const form = document.querySelector<HTMLFormElement>("form[data-signal-search]");
  let results = document.querySelector<HTMLElement>("#signal-results");
  if (!root || !controls || !status || !cancel || !full || !results) return;

  const kind = root.dataset.signalPreview;
  if (kind !== "archive" && kind !== "search") return;
  if (kind === "search" && !form) return;
  const locale = document.documentElement.lang;
  const labels = Object.fromEntries(["ready", "loading", "success", "error", "cancelled"].map(key => [key, controls.dataset[key] ?? ""]));
  if (Object.values(labels).some(value => !value || value.length > 300)) return;
  const publicPath = kind === "search" ? new URL(form?.action ?? location.href).pathname : location.pathname;
  const keys = new Set(["q", "scope", "mode", "limit", "after"]);
  let epoch = 0;
  let active: XMLHttpRequest | null = null;
  let expected: URL | null = null;

  function destination(value: string): URL | null {
    if (value.length > 8192 || !URL.canParse(value, location.href)) return null;
    const url = new URL(value, location.href);
    let path: string;
    try {
      path = decodeURIComponent(url.pathname);
    } catch {
      return null;
    }
    if (
      url.origin !== location.origin || !["http:", "https:"].includes(url.protocol) ||
      url.username || url.password || url.hash || url.pathname !== publicPath ||
      /^\/(?:admin|api|preview)(?:\/|$)/i.test(path) ||
      /^\/_pressprout\/(?:api|editorial|diagnostics|preview|admin|desk)(?:\/|$)/i.test(path)
    ) {
      return null;
    }
    const seen = new Set<string>();
    for (const [key, value] of url.searchParams) {
      if (!keys.has(key) || seen.has(key) || value.length > 4096 || /[\u0000-\u001f\u007f]/.test(value)) return null;
      seen.add(key);
    }
    return url;
  }

  function busy(value: boolean) {
    results!.setAttribute("aria-busy", String(value));
    cancel!.disabled = !value;
  }

  function stop(announce: boolean) {
    epoch++;
    const previous = active;
    active = null;
    expected = null;
    previous?.abort();
    busy(false);
    if (announce) {
      status!.textContent = labels.cancelled!;
      (form?.querySelector<HTMLInputElement>("input[name=q]") ?? results!.querySelector<HTMLElement>("#results-heading"))?.focus({preventScroll: true});
    }
  }

  function fail(ticket: number) {
    if (ticket !== epoch) return;
    active = null;
    busy(false);
    status!.textContent = labels.error!;
  }

  // Positive markup contract: only the native result list, never article HTML,
  // forms, scripts, images, inline handlers or response-side HTMX directives.
  function fragment(html: string): HTMLElement | null {
    if (html.length > 2 * 1024 * 1024) return null;
    const doc = new DOMParser().parseFromString(html, "text/html");
    if (doc.documentElement.lang !== locale || doc.querySelectorAll("#signal-results").length !== 1) return null;
    const candidate = doc.querySelector<HTMLElement>("#signal-results");
    if (!candidate || candidate.dataset.signalKind !== kind || candidate.dataset.signalLocale !== locale) return null;
    if (candidate.querySelectorAll("#results-heading").length !== 1) return null;
    const tags = new Set(["SECTION", "H2", "OL", "LI", "ARTICLE", "A", "P", "SPAN", "DIV", "TIME"]);
    const attributes = new Set(["id", "class", "href", "hreflang", "lang", "dir", "datetime", "rel", "role", "tabindex", "aria-hidden", "aria-labelledby", "data-signal-kind", "data-signal-locale", "data-signal-next"]);
    for (const element of [candidate, ...candidate.querySelectorAll("*")]) {
      if (!tags.has(element.tagName)) return null;
      if (element.id && !["signal-results", "results-heading"].includes(element.id)) return null;
      for (const attribute of element.attributes) {
        if (!attributes.has(attribute.name)) return null;
      }
      if (element instanceof HTMLAnchorElement) {
        const href = element.getAttribute("href") ?? "";
        if (!href || !URL.canParse(href, location.href)) return null;
        const url = new URL(href, location.href);
        if (url.origin !== location.origin || !["http:", "https:"].includes(url.protocol) || url.username || url.password) return null;
      }
    }
    return candidate;
  }

  function accept(ticket: number, url: URL, pagination: boolean, response: HtmxResponseInfo) {
    if (ticket !== epoch) return;
    const xhr = response.xhr;
    if (
      xhr.status !== 200 || xhr.responseURL !== url.href ||
      !xhr.getResponseHeader("Content-Type")?.toLowerCase().startsWith("text/html") ||
      /^hx-/im.test(xhr.getAllResponseHeaders())
    ) {
      fail(ticket);
      return;
    }
    const selected = fragment(xhr.responseText);
    if (!selected) {
      fail(ticket);
      return;
    }
    htmx.swap(results!, selected.outerHTML, {
      swapStyle: "outerHTML", swapDelay: 0, settleDelay: 0, ignoreTitle: true,
    });
    results = document.querySelector<HTMLElement>("#signal-results");
    full!.href = url.href;
    full!.hidden = false;
    active = null;
    busy(false);
    status!.textContent = labels.success!;
    if (pagination) {
      results?.querySelector<HTMLElement>("#results-heading")?.focus({preventScroll: false});
    }
  }

  function load(url: URL, pagination: boolean) {
    stop(false);
    const ticket = epoch;
    expected = url;
    full!.href = url.href;
    full!.hidden = false;
    busy(true);
    status!.textContent = labels.loading!;
    void htmx.ajax("get", url.href, {
      source: status!, target: results!,
      headers: {"Cache-Control": "no-cache"},
      handler: (_element, response) => {
        try {
          accept(ticket, url, pagination, response);
        } catch {
          fail(ticket);
        }
      },
    }).catch(() => fail(ticket));
  }

  document.addEventListener("htmx:beforeRequest", event => {
    const detail = (event as CustomEvent<HtmxResponseInfo & {elt: Element}>).detail;
    const target = destination(detail.pathInfo.finalRequestPath);
    if (detail.elt !== status || !expected || detail.requestConfig.verb !== "get" || target?.href !== expected.href) {
      event.preventDefault();
      return;
    }
    active = detail.xhr;
  });

  form?.addEventListener("input", () => {
    if (active) {
      stop(false);
      status.textContent = labels.cancelled!;
    }
  });
  form?.addEventListener("submit", event => {
    if (event.defaultPrevented) return;
    const url = new URL(form.action);
    url.search = "";
    for (const [name, value] of new FormData(form)) {
      if (typeof value !== "string" || !keys.has(name)) return;
      url.searchParams.append(name, value);
    }
    const target = destination(url.href);
    if (!target) return;
    event.preventDefault();
    load(target, false);
  });
  root.addEventListener("click", event => {
    if (event.defaultPrevented || event.button !== 0 || event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) return;
    const link = (event.target as Element).closest<HTMLAnchorElement>("a[data-signal-next]");
    if (!link || !results?.contains(link)) return;
    const target = destination(link.href);
    if (!target) return;
    event.preventDefault();
    load(target, true);
  });
  cancel.addEventListener("click", () => stop(true));
  window.addEventListener("pagehide", () => stop(false));
  window.addEventListener("pageshow", event => {
    if (event.persisted) location.reload();
  });
  controls.hidden = false;
  status.textContent = labels.ready!;
}

void start();
