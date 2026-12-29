// The article list's state lives in its address, so a filtered, sorted page can be reloaded,
// bookmarked and shared: /admin/articles?status=drafts&type=post&lang=uk&category=<id>
// &author=<id>&month=2026-11&s=seed&orderby=title&order=asc&paged=2. Trash is /admin/trash with
// the same filters. These helpers read that address, write it and turn it into the API request.

export type LibraryStatus = "" | "mine" | "published" | "drafts" | "scheduled" | "private" | "trash";
export type LibraryOrderBy = "" | "date" | "title" | "author";
export type LibraryOrder = "" | "asc" | "desc";

export interface LibraryQuery {
  status: LibraryStatus;
  garden?: string;
  type: string;
  lang: string;
  category: string;
  author: string;
  month: string;
  s: string;
  orderby: LibraryOrderBy;
  order: LibraryOrder;
  /** Only articles whose draft has no value for this field ID; set by a link in the type editor. */
  without?: string;
  paged: number;
}

export const articlesPath = "articles";
export const trashPath = "trash";

const activeStatuses: readonly LibraryStatus[] = ["mine", "published", "drafts", "scheduled", "private"];
const orders: readonly LibraryOrderBy[] = ["date", "title", "author"];
const uuidPattern = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i;
const monthPattern = /^(?!0000|9999)\d{4}-(0[1-9]|1[0-2])$/;

/** The offset is zero-based. A page starting exactly at the limit is valid. */
export function lastLibraryPage(perPage: number, maxOffset?: number): number {
  if (!Number.isSafeInteger(perPage) || perPage < 1) return 1;
  if (maxOffset === undefined) return Math.floor((Number.MAX_SAFE_INTEGER - 1) / perPage) + 1;
  if (!Number.isSafeInteger(maxOffset) || maxOffset < 0) return 1;
  return Math.min(Number.MAX_SAFE_INTEGER, Math.floor(maxOffset / perPage) + 1);
}

export const emptyLibraryQuery: LibraryQuery = {status: "", type: "", lang: "", category: "", author: "", month: "", s: "",
  orderby: "", order: "", paged: 1};

/** Reads the list's address; values it cannot use are ignored rather than sent to the server. */
export function readLibraryQuery(query: URLSearchParams, trash = false): LibraryQuery {
  const text = (name: string) => (query.get(name) ?? "").trim();
  const status = text("status") as LibraryStatus;
  const orderby = text("orderby") as LibraryOrderBy;
  const order = text("order");
  const paged = Number.parseInt(text("paged"), 10);
  const id = (name: string) => uuidPattern.test(text(name)) ? text(name).toLowerCase() : "";
  const garden = text("garden").slice(0, 48);
  return {
    status: trash ? "trash" : activeStatuses.includes(status) ? status : "",
    ...(garden && garden !== "all" ? {garden} : {}),
    type: text("type").slice(0, 129),
    lang: text("lang").slice(0, 35),
    category: id("category"),
    author: id("author"),
    month: monthPattern.test(text("month")) ? text("month") : "",
    // Trash does not search: the server matches only active drafts.
    s: trash ? "" : text("s"),
    orderby: orders.includes(orderby) ? orderby : "",
    order: order === "asc" || order === "desc" ? order : "",
    ...(!trash && id("without") ? {without: id("without")} : {}),
    paged: Number.isSafeInteger(paged) && paged > 1 ? paged : 1,
  };
}

/** The desk address of a list state. Defaults are left out so addresses stay short. */
export function libraryHref(query: LibraryQuery, deskHref: (path: string, query: Record<string, string | number>) => string): string {
  const trash = query.status === "trash";
  return deskHref(trash ? trashPath : articlesPath, {
    status: trash ? "" : query.status,
    ...(query.garden && query.garden !== "all" ? {garden: query.garden} : {}),
    type: query.type, lang: query.lang, category: query.category, author: query.author, month: query.month,
    s: trash ? "" : query.s, orderby: query.orderby, order: query.order, ...(!trash && query.without ? {without: query.without} : {}), paged: query.paged > 1 ? query.paged : "",
  });
}

/** A new list state from the current one. Any change other than the page starts at page 1. */
export function changeLibraryQuery(query: LibraryQuery, change: Partial<LibraryQuery>): LibraryQuery {
  const next = {...query, ...change};
  if (!("paged" in change)) next.paged = 1;
  return next;
}

/** The query string of GET /api/v1/content for one numbered page. */
export function libraryRequest(query: LibraryQuery, perPage: number, typeID?: string): string {
  const params = new URLSearchParams({page: String(query.paged), per_page: String(perPage)});
  const add = (name: string, value: string) => { if (value) params.set(name, value); };
  add("status", query.status);
  if (query.garden && query.garden !== "all") add("garden", query.garden);
  if (typeID) add("type_id", typeID);
  else add("type_key", query.type);
  add("locale", query.lang);
  add("category", query.category);
  add("author", query.author);
  add("month", query.month);
  add("q", query.s);
  add("orderby", query.orderby);
  add("order", query.order);
  add("without_field", query.without ?? "");
  return params.toString();
}

/** The query string of GET /api/v1/content/filters: counts follow the type and language filters. */
export function filtersRequest(query: LibraryQuery, typeID?: string): string {
  const params = new URLSearchParams();
  if (query.garden && query.garden !== "all") params.set("garden", query.garden);
  if (typeID) params.set("type_id", typeID);
  else if (query.type) params.set("type_key", query.type);
  if (query.lang) params.set("locale", query.lang);
  return params.toString();
}

/** The sort the table shows: the address's, or the server's default, newest first. */
export function librarySort(query: LibraryQuery): {key: string; direction: "asc" | "desc"} {
  const key = query.orderby || "date";
  const direction = query.order || (key === "date" ? "desc" : "asc");
  return {key, direction};
}

/** True when the list shows a subset chosen by search or filters rather than a whole view. */
export function libraryFiltered(query: LibraryQuery): boolean {
  return !!(query.type || query.lang || query.category || query.author || query.month || query.s || query.without);
}
