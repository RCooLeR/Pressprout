export type SearchContext = { q: string; type: string };
export function current() {
  const params = new URLSearchParams(location.search);
  return { locale: params.get("locale") || "", path: params.get("path") || "",
    q: params.get("q") || "", type: params.get("type") || "" };
}
export function move(locale: string, path = "", search?: SearchContext) {
  const params = new URLSearchParams();
  if (locale) params.set("locale", locale);
  if (path) params.set("path", path);
  if (search?.q) params.set("q", search.q);
  if (search?.q && search.type) params.set("type", search.type);
  history.pushState(null, "", `?${params}`);
  window.dispatchEvent(new PopStateEvent("popstate"));
  window.scrollTo({ top: 0 });
}
