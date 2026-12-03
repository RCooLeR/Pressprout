import { ref, computed, watch, onMounted, onUnmounted } from "vue";
import { api, contentPath, origin, publicTypes, read } from "./api";
import type { Article, ContentType, Item, Nav, Page, Site } from "./api";
import { isRightToLeft, words } from "./locale";
import { current, move } from "./routing";

export function useReader() {
  const route = ref(current());
  const locales = ref<string[]>([]);
  const defaultLocale = ref("");
  const site = ref<Site | null>(null);
  const nav = ref<Nav[]>([]);
  const items = ref<Item[]>([]);
  const types = ref<ContentType[]>([]);
  const article = ref<Article | null>(null);
  const cursor = ref("");
  const query = ref(route.value.q);
  const selectedType = ref(route.value.type);
  const status = ref<"loading" | "ready" | "error">("loading");
  const busy = ref(false);
  const retry = ref(0);
  let base = "";
  try { base = origin(window.PRESSPROUT_PUBLIC_ORIGIN); } catch { /* shown as error */ }
  const locale = computed(() => route.value.locale || defaultLocale.value);
  const t = computed(() => words(locale.value));
  let generation = 0;
  let more: AbortController | null = null;
  let language: AbortController | null = null;

  const pop = () => { language?.abort(); route.value = current(); };
  onMounted(() => addEventListener("popstate", pop));
  onUnmounted(() => {
    removeEventListener("popstate", pop);
    more?.abort();
    language?.abort();
  });
  watch(() => [route.value.q, route.value.type], () => {
    query.value = route.value.q;
    selectedType.value = route.value.type;
  });
  watch(locale, () => {
    document.documentElement.lang = locale.value || "en";
    document.documentElement.dir = isRightToLeft(locale.value) ? "rtl" : "ltr";
  }, { immediate: true });
  watch(retry, (_, __, cleanup) => {
    const controller = new AbortController();
    cleanup(() => controller.abort());
    if (!base) { status.value = "error"; return; }
    read<{ default_locale: string; locales: string[] }>(base, "/_pressprout/api/v1/locales", controller.signal)
      .then(data => { locales.value = data.locales; defaultLocale.value = data.default_locale; })
      .catch(error => { if (error.name !== "AbortError") status.value = "error"; });
  }, { immediate: true });

  watch([locale, locales, () => route.value.path, () => route.value.q, () => route.value.type, retry], (_, __, cleanup) => {
    if (!base || !locale.value || !locales.value.length) return;
    const controller = new AbortController();
    const sequence = ++generation;
    more?.abort();
    language?.abort();
    busy.value = false;
    status.value = "loading";
    article.value = null;
    site.value = null;
    nav.value = [];
    items.value = [];
    cursor.value = "";
    cleanup(() => { controller.abort(); more?.abort(); generation++; });
    if (!locales.value.includes(locale.value)) { status.value = "error"; return; }
    const selectedLocale = locale.value;
    const selectedRoute = route.value;
    const signal = controller.signal;
    Promise.all([
      read<Site>(base, api("site", { locale: selectedLocale }), signal),
      read<{ items: Nav[] }>(base, api("navigation", { locale: selectedLocale, location: "primary" }), signal),
      read<Page>(base, contentPath(selectedLocale, selectedRoute.q, selectedRoute.type), signal),
      selectedRoute.path ? read<Article>(base, api("content/resolve", { path: selectedRoute.path }), signal) : Promise.resolve(null),
      publicTypes(base, selectedLocale, signal),
    ]).then(([newSite, navigation, page, detail, availableTypes]) => {
      if (sequence !== generation) return;
      if (detail && detail.locale !== selectedLocale) throw new Error("Locale mismatch");
      site.value = newSite;
      nav.value = navigation.items;
      items.value = page.items;
      cursor.value = page.next_cursor || "";
      article.value = detail;
      types.value = availableTypes;
      status.value = "ready";
    }).catch(error => {
      if (error.name !== "AbortError" && sequence === generation) status.value = "error";
    });
  }, { immediate: true });

  async function loadMore() {
    if (!cursor.value || busy.value) return;
    const sequence = generation;
    const controller = new AbortController();
    more = controller;
    busy.value = true;
    try {
      const page = await read<Page>(base, contentPath(locale.value, route.value.q, route.value.type, cursor.value), controller.signal);
      if (sequence === generation) {
        items.value.push(...page.items);
        cursor.value = page.next_cursor || "";
      }
    } catch {
      if (sequence === generation && !controller.signal.aborted) status.value = "error";
    } finally {
      if (sequence === generation) busy.value = false;
      if (more === controller) more = null;
    }
  }
  async function changeLanguage(selected: string, path = "") {
    language?.abort();
    const previous = route.value;
    if (!previous.q || !previous.type) { move(selected, path, previous); return; }
    const controller = new AbortController();
    language = controller;
    try {
      const available = await publicTypes(base, selected, controller.signal);
      if (!controller.signal.aborted) {
        move(selected, path, { q: previous.q, type: available.some(x => x.selector === previous.type) ? previous.type : "" });
      }
    } catch {
      if (!controller.signal.aborted) status.value = "error";
    }
  }
  return { route, locales, site, nav, items, types, article, cursor, query,
    selectedType, status, busy, retry, base, locale, t, loadMore, changeLanguage };
}
export type Reader = ReturnType<typeof useReader>;
