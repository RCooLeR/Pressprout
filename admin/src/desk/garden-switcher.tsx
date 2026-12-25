import type {GardenSummary, Session} from "../api";
import {useMessages} from "../desk-language";
import {gardensMessages} from "../features/settings/gardens-messages";
import {deskHref, navigate} from "./router";
import type {DeskLocation} from "./router";

const gardenStorageKey = "pressprout.desk.garden";

export interface ActiveGardenState {
  /** "" when single-garden, "all" when showing all gardens, or the chosen garden's key. */
  gardenKey: string;
  /** The chosen garden when a single garden is selected; undefined for "all" or single-garden sites. */
  activeGarden?: GardenSummary;
  /** True when the site has more than one garden. */
  multiGarden: boolean;
}

function readStoredGarden(): string {
  try { return localStorage.getItem(gardenStorageKey) ?? ""; }
  catch { return ""; }
}

function writeStoredGarden(value: string) {
  try {
    if (value) localStorage.setItem(gardenStorageKey, value);
    else localStorage.removeItem(gardenStorageKey);
  } catch { /* Ignore storage quota/privacy mode errors. */ }
}

export function resolveActiveGarden(session: Session, query: URLSearchParams): ActiveGardenState {
  const gardens = session.gardens ?? [];
  if (gardens.length <= 1) {
    return {gardenKey: "", activeGarden: gardens[0], multiGarden: false};
  }
  const urlKey = (query.get("garden") ?? "").trim();
  const chosen = urlKey || readStoredGarden() || "all";
  if (chosen === "all") {
    return {gardenKey: "all", activeGarden: undefined, multiGarden: true};
  }
  const matched = gardens.find(g => g.key === chosen);
  if (matched) {
    return {gardenKey: matched.key, activeGarden: matched, multiGarden: true};
  }
  return {gardenKey: "all", activeGarden: undefined, multiGarden: true};
}

export function withGardenParam(href: string, gardenKey: string): string {
  if (!gardenKey || gardenKey === "all") return href;
  try {
    const url = new URL(href, "http://desk.local");
    if (!url.searchParams.has("garden")) {
      url.searchParams.set("garden", gardenKey);
    }
    return url.pathname + url.search + url.hash;
  } catch {
    return href;
  }
}

export function GardenSwitcher({session, location}: {session: Session; location: DeskLocation}) {
  const t = useMessages(gardensMessages);
  const gardens = session.gardens ?? [];
  if (gardens.length <= 1) return null;
  const {gardenKey} = resolveActiveGarden(session, location.query);
  const onChange = (nextKey: string) => {
    writeStoredGarden(nextKey);
    const params = new URLSearchParams(location.query);
    if (nextKey === "all") params.delete("garden");
    else params.set("garden", nextKey);
    // Reset pagination when switching gardens on list screens.
    params.delete("paged");
    navigate(deskHref(location.path, params));
  };
  return (
    <label className="ps-garden-switcher-wrap">
      <span className="visually-hidden">{t("Switch garden")}</span>
      <select
        className="ps-garden-switcher"
        aria-label={t("Switch garden")}
        value={gardenKey || "all"}
        onChange={event => onChange(event.target.value)}
      >
        <option value="all">{t("All gardens")}</option>
        {gardens.map(g => (
          <option key={g.garden_id} value={g.key}>
            {g.parent_garden_id && !g.main ? `↳ ${g.name}` : g.name}{g.main ? ` (${t("Main")})` : ""}
          </option>
        ))}
      </select>
    </label>
  );
}
