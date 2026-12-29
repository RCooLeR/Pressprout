// One admin menu section per content type, like WordPress post types ("Posts", "Pages",
// "Books"): its own list (/admin/articles?type=<key>) and an "Add new" entry. Types an operator
// hid in their settings, and reusable sections, stay out of the menu.
import type {ContentType, Session} from "../../api";
import type {DeskIconName} from "../../desk-icons";
import {deskMessage} from "../../desk/registry";
import type {DeskMenuContext, DeskMenuEntry, DeskMenuSectionDefinition, DeskMessage} from "../../desk/registry";
import {isReusableSectionType} from "../../sections";
import {builtInTypeLabels} from "./type-labels";
import {typeQueryValue} from "./type-ref";
import {typesMessages} from "./types-messages";

/** The menu icons an operator can choose for a type, with their labels in the settings screen. */
export const typeMenuIcons = [
  ["articles", "Icon: Articles"], ["types", "Icon: Types"], ["guides", "Icon: Guides"], ["calendar", "Icon: Calendar"],
  ["packages", "Icon: Packages"], ["media", "Icon: Media"], ["downloads", "Icon: Downloads"], ["navigation", "Icon: Navigation"],
  ["taxonomy", "Icon: Taxonomy"], ["users", "Icon: Users"], ["network", "Icon: Network"], ["mail", "Icon: Mail"], ["reading", "Icon: Reading"],
] as const satisfies readonly (readonly [DeskIconName, keyof typeof typesMessages])[];

/** Below Pages (6) and above Media (12), keeping all content types grouped together. */
export const defaultTypeMenuOrder = 8;
const articlesScreen = "articles";

function defaultOrderForType(type: ContentType): number {
  if ((type.namespace ?? "core") === "core") {
    if (type.key === "post") return 5;
    if (type.key === "page") return 6;
  }
  return defaultTypeMenuOrder;
}

const messageCache = new Map<string, DeskMessage>();

/** An operator's own label: shown as written in every desk language. */
function literal(text: string): DeskMessage {
  const cached = messageCache.get(`literal\0${text}`);
  if (cached) return cached;
  const message = {catalog: {[text]: text}, key: text};
  messageCache.set(`literal\0${text}`, message);
  return message;
}

/** A translated template around an operator's label ("All {label}"). */
function templated(key: "All {label}" | "Add new {label}", label: string): DeskMessage {
  const id = `${key}\0${label}`;
  const cached = messageCache.get(id);
  if (cached) return cached;
  const message = deskMessage(typesMessages, key, {label});
  messageCache.set(id, message);
  return message;
}

export function typeMenuIcon(name: string | undefined): DeskIconName {
  return typeMenuIcons.find(([icon]) => icon === name)?.[0] ?? "articles";
}

function defaultTypeMenuIcon(type: ContentType): DeskIconName {
  if (type.settings?.menu_icon) return typeMenuIcon(type.settings.menu_icon);
  switch (type.key) {
    case "documentation":
    case "docs":
      return "guides";
    case "page":
      return "reading";
    default:
      return "articles";
  }
}

export function menuTypes(types: readonly ContentType[]) {
  return types.filter(type => !isReusableSectionType(type) && !type.settings?.hide_from_menu)
    .sort((left, right) => left.label.localeCompare(right.label) || left.type_id.localeCompare(right.type_id));
}

export function typeMenu(_session: Session, {types = []}: DeskMenuContext): {sections: DeskMenuSectionDefinition[]; entries: DeskMenuEntry[]} {
  const sections: DeskMenuSectionDefinition[] = [];
  const entries: DeskMenuEntry[] = [];
  menuTypes(types).forEach((type, index) => {
    const settings = type.settings ?? {};
    const id = `type:${type.type_id}` as const;
    const singular = settings.singular_label || type.label;
    const plural = settings.plural_label || type.label;
    // Built-in Post and Page are named in the desk language until an operator labels them.
    const own = builtInTypeLabels(type);
    const label = settings.menu_label || settings.plural_label ? literal(settings.menu_label || plural)
      : own ? deskMessage(typesMessages, own.plural) : literal(plural);
    sections.push({id, label, icon: defaultTypeMenuIcon(type),
      order: (settings.menu_position || defaultOrderForType(type)) + index / 1000});
    const typeParam = typeQueryValue(type, types);
    entries.push({section: id, screen: articlesScreen, order: 10, path: "articles", query: {type: typeParam}, exact: true,
      label: settings.all_items_label ? literal(settings.all_items_label)
        : own && !settings.plural_label ? deskMessage(typesMessages, own.all) : templated("All {label}", plural)});
    entries.push({section: id, screen: articlesScreen, order: 20, path: "articles/new", query: {type: typeParam}, exact: true,
      label: settings.add_new_label ? literal(settings.add_new_label)
        : own && !settings.singular_label ? deskMessage(typesMessages, own.add) : templated("Add new {label}", singular),
      visible: (_reader, {canCreate}) => canCreate});
  });
  return {sections, entries};
}
