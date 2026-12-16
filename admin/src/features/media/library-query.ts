// The library's view state, kept in the address (/admin/media?mode=list&type=image&item=…) so a
// filtered library or an open attachment can be reloaded, bookmarked and shared. Parsing is
// strict: unknown values fall back to the defaults instead of reaching the API.
import {mediaTypes} from "./media-api";
import type {MediaType} from "./media-api";

export const detailTabs = ["details", "versions", "rights", "usage", "package"] as const;
export type DetailTab = typeof detailTabs[number];

export interface LibraryQuery {
  mode: "grid" | "list";
  type: MediaType | "";
  /** YYYY-MM, UTC. */
  month: string;
  unattached: boolean;
  /** Literal filename prefix. */
  search: string;
  /** The logical file whose attachment details are open. */
  item: string;
  /** A version of that file other than its newest. */
  version: string;
  territory?: string;
  tab: DetailTab;
}

export const defaultLibraryQuery: LibraryQuery = {mode: "grid", type: "", month: "", unattached: false, search: "", item: "", version: "", tab: "details"};

const uuid = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i;
const month = /^\d{4}-(0[1-9]|1[0-2])$/;

export function parseLibraryQuery(params: URLSearchParams): LibraryQuery {
  const type = params.get("type") ?? "";
  const tab = params.get("tab") ?? "";
  const item = params.get("item") ?? "";
  const version = params.get("version") ?? "";
  const territory = params.get("territory") ?? "";
  const search = (params.get("s") ?? "").slice(0, 255);
  return {
    mode: params.get("mode") === "list" ? "list" : "grid",
    type: (mediaTypes as readonly string[]).includes(type) ? type as MediaType : "",
    month: month.test(params.get("month") ?? "") ? params.get("month") as string : "",
    unattached: params.get("unattached") === "1",
    search: /[/\\]/.test(search) ? "" : search,
    item: uuid.test(item) ? item.toLowerCase() : "",
    version: uuid.test(item) && uuid.test(version) ? version.toLowerCase() : "",
    ...(uuid.test(item) && /^[A-Z]{2}$/.test(territory) ? {territory} : {}),
    tab: uuid.test(item) && (detailTabs as readonly string[]).includes(tab) ? tab as DetailTab : "details",
  };
}

/** The address query for a view state; defaults are left out. */
export function libraryParams(query: LibraryQuery): Record<string, string> {
  const params: Record<string, string> = {};
  if (query.mode === "list") params.mode = "list";
  if (query.type) params.type = query.type;
  if (query.month) params.month = query.month;
  if (query.unattached) params.unattached = "1";
  if (query.search) params.s = query.search;
  if (query.item) {
    params.item = query.item;
    if (query.version) params.version = query.version;
    if (query.tab !== "details") params.tab = query.tab;
    if (query.territory && query.territory !== "GLOBAL") params.territory = query.territory;
  }
  return params;
}

/** True when the two states list the same items (only the open attachment differs). */
export function sameListing(a: LibraryQuery, b: LibraryQuery) {
  return a.type === b.type && a.month === b.month && a.unattached === b.unattached && a.search === b.search;
}
