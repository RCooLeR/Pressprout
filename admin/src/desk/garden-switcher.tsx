import {useState} from "react";
import {can} from "../api";
import type {GardenSummary, Session} from "../api";
import {useMessages} from "../desk-language";
import {gardensMessages} from "../features/settings/gardens-messages";
import {deskHref, navigate, useDeskLocation} from "./router";
import type {DeskLocation} from "./router";

type GardenAccount = Pick<Session, "site_id" | "user_id" | "username" | "gardens" | "grants">;

// Each account keeps its own choice: people share browsers, and one's garden is not the next one's.
const gardenStorageKey = (account: GardenAccount) => `pressprout.desk.garden:${account.site_id ?? ""}:${account.user_id ?? account.username}`;

export interface ActiveGardenState {
  /** "" when single-garden, "all" when showing all gardens, or the chosen garden's key. */
  gardenKey: string;
  /** The chosen garden when a single garden is selected; undefined for "all" or single-garden sites. */
  activeGarden?: GardenSummary;
  /** True when the account may use more than one garden. */
  multiGarden: boolean;
}

/** The gardens that the account's grants reach: those they name and the gardens directly below them. */
export function usableGardens({gardens = [], grants = []}: Pick<Session, "gardens" | "grants">): readonly GardenSummary[] {
  if (!grants.length || grants.some(grant => grant.all_gardens)) return gardens;
  const named = new Set(grants.flatMap(grant => grant.gardens ?? []));
  return gardens.filter(garden => named.has(garden.garden_id) || (!!garden.parent_garden_id && named.has(garden.parent_garden_id)));
}

function readStoredGarden(account: GardenAccount): string {
  try { return localStorage.getItem(gardenStorageKey(account)) ?? ""; }
  catch { return ""; }
}

function writeStoredGarden(account: GardenAccount, value: string) {
  try {
    if (value) localStorage.setItem(gardenStorageKey(account), value);
    else localStorage.removeItem(gardenStorageKey(account));
  } catch { /* Ignore storage quota/privacy mode errors. */ }
}

export function resolveActiveGarden(session: Session, query: URLSearchParams): ActiveGardenState {
  if ((session.gardens?.length ?? 0) <= 1) {
    return {gardenKey: "", activeGarden: session.gardens?.[0], multiGarden: false};
  }
  const gardens = usableGardens(session);
  if (gardens.length === 1) {
    return {gardenKey: gardens[0].key, activeGarden: gardens[0], multiGarden: false};
  }
  const urlKey = (query.get("garden") ?? "").trim();
  const chosen = urlKey || readStoredGarden(session) || "all";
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

const gardenLabel = (garden: GardenSummary, main: string) =>
  garden.main ? `${garden.name} (${main})` : garden.parent_garden_id ? `↳ ${garden.name}` : garden.name;

export interface NewItemGarden {
  /** The garden the item goes into; undefined while the account still has to choose one. */
  garden?: GardenSummary;
  gardens: readonly GardenSummary[];
  choose: (gardenID: string) => void;
}

/** The garden of a new item: the one chosen for it or in the switcher, else the main one if the account may use it. */
export function useNewItemGarden(session: Session): NewItemGarden {
  const {activeGarden} = resolveActiveGarden(session, useDeskLocation().query);
  const gardens = usableGardens(session);
  // The switcher moved on: a choice made before that no longer holds.
  const [choice, setChoice] = useState<{within?: string; id: string}>();
  const chosen = choice && choice.within === activeGarden?.garden_id ? gardens.find(garden => garden.garden_id === choice.id) : undefined;
  return {garden: chosen ?? activeGarden ?? gardens.find(garden => garden.main), gardens,
    choose: id => setChoice({within: activeGarden?.garden_id, id})};
}

/** The required choice of a new item's garden, for a form of an account with several. */
export function GardenSelect({item: {garden, gardens, choose}, ...control}: {
  item: NewItemGarden; id?: string; form?: string; className?: string; disabled?: boolean;
}) {
  const t = useMessages(gardensMessages);
  return <select {...control} required value={garden?.garden_id ?? ""} onChange={event => choose(event.target.value)}>
    {!garden && <option value="">{t("Choose a garden")}</option>}
    {gardens.map(item => <option key={item.garden_id} value={item.garden_id}>{gardenLabel(item, t("Main"))}</option>)}
  </select>;
}

export function GardenSwitcher({session, location}: {session: Session; location: DeskLocation}) {
  const t = useMessages(gardensMessages);
  const gardens = usableGardens(session);
  if (gardens.length <= 1) return null;
  const {gardenKey} = resolveActiveGarden(session, location.query);
  const onChange = (nextKey: string) => {
    if (nextKey === "__manage__") {
      navigate(deskHref("settings/gardens"));
      return;
    }
    writeStoredGarden(session, nextKey);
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
          <option key={g.garden_id} value={g.key}>{gardenLabel(g, t("Main"))}</option>
        ))}
        {can(session, "settings") && <option value="__manage__">{t("Manage gardens…")}</option>}
      </select>
    </label>
  );
}
