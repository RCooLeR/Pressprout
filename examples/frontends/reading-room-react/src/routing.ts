export function current() {
  const q = new URLSearchParams(location.search);
  return { locale: q.get("locale") || "", path: q.get("path") || "" };
}
export function move(locale: string, path = "") {
  const q = new URLSearchParams();
  if (locale) q.set("locale", locale);
  if (path) q.set("path", path);
  history.pushState(null, "", `?${q}`);
  window.dispatchEvent(new PopStateEvent("popstate"));
  window.scrollTo({ top: 0 });
}
