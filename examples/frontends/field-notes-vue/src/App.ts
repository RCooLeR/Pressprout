import { h } from "vue";
import { localPath } from "./api";
import { navigation } from "./navigation";
import { move } from "./routing";
import { useReader, type Reader } from "./useReader";
import { articleView, storiesView } from "./views";

function searchForm(reader: Reader) {
  const { query, selectedType, types, route, locale, t, retry } = reader;
  const w = t.value;
  const options = [h("option", { value: "" }, w.allTypes)];
  if (selectedType.value && !types.value.some(x => x.selector === selectedType.value)) {
    options.push(h("option", { value: selectedType.value }, selectedType.value));
  }
  options.push(...types.value.map(x => h("option", { value: x.selector }, x.label)));
  return h("form", { class: "search-form", role: "search", onSubmit: (event: Event) => {
    event.preventDefault();
    const q = query.value.trim();
    const type = q ? selectedType.value : "";
    if (q === route.value.q && type === route.value.type) retry.value++;
    move(locale.value, "", { q, type });
  } }, [
    h("div", { class: "search-field" }, [
      h("label", { for: "search-query" }, w.search),
      h("input", { id: "search-query", type: "search", value: query.value,
        placeholder: w.searchPlaceholder,
        onInput: (event: Event) => query.value = (event.target as HTMLInputElement).value }),
    ]),
    h("div", { class: "search-field" }, [
      h("label", { for: "search-type" }, w.contentType),
      h("select", { id: "search-type", value: selectedType.value,
        onChange: (event: Event) => selectedType.value = (event.target as HTMLSelectElement).value }, options),
    ]),
    h("button", { type: "submit" }, w.searchSubmit),
    route.value.q ? h("button", { type: "button", onClick: () => move(locale.value) }, w.clearSearch) : null,
  ]);
}

export default { setup() {
  const reader = useReader();
  return () => {
    const { t, locale, site, locales, article, nav, base, route, status, retry, changeLanguage } = reader;
    const w = t.value;
    const l = locale.value;
    const title = site.value?.site_title || w.home;
    const tagline = site.value?.tagline || w.intro;
    return h("div", { class: "shell" }, [
      h("a", { class: "skip", href: "#main" }, w.latest),
      h("header", { class: "masthead" }, [
        h("div", { class: "brand" }, [
          h("button", { class: "brandmark", "aria-label": w.home, onClick: () => move(l) }, "◒"),
          h("div", [h("button", { class: "brandname", onClick: () => move(l) }, title), h("span", tagline)]),
        ]),
        h("div", { class: "header-right" }, [
          h("label", { for: "language" }, w.language),
          h("select", { id: "language", value: l, onChange: (event: Event) => {
            const selected = (event.target as HTMLSelectElement).value;
            const target = article.value?.translations.find(x => x.locale === selected);
            void changeLanguage(selected, target ? localPath(target.url, base) || "" : "");
          } }, locales.value.map(x => h("option", { value: x }, x.toUpperCase()))),
        ]),
      ]),
      h("nav", { class: "topnav", "aria-label": w.navigation }, [
        h("button", { onClick: () => move(l) }, w.latest), navigation(nav.value, base, l),
      ]),
      h("main", { id: "main", tabindex: -1 }, [
        !route.value.path ? searchForm(reader) : null,
        status.value === "loading" ? h("p", { class: "notice", role: "status" }, w.loading) :
          status.value === "error" ? h("section", { class: "notice", role: "alert" }, [
            h("p", w.error), h("button", { onClick: () => retry.value++ }, w.retry),
          ]) : article.value ? articleView(reader) : storiesView(reader),
      ]),
      h("footer", [h("span", `◒  ${title}`), h("span", tagline)]),
    ]);
  };
} };
