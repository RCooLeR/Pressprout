// One admin menu section per content type, like WordPress post types ("Posts", "Pages",
// "Books"): its own list (/admin/articles?type=<key>) and an "Add new" entry. Types an operator
// hid in their settings, and reusable sections, stay out of the menu.
import type {ContentType, Session} from "../../api";
import type {DeskIconName} from "../../desk-icons";
import {translateMessage} from "../../desk-language";
import {defineMessages} from "../../desk-language-packs";
import type {DeskMenuContext, DeskMenuEntry, DeskMenuSectionDefinition, DeskMessage} from "../../desk/registry";
import {reusableSectionType} from "../../sections";
import {typesMessages} from "./types-messages";

/** The menu icons an operator can choose for a type, with their labels in the settings screen. */
export const typeMenuIcons = [
  ["articles", "Icon: Articles"], ["types", "Icon: Types"], ["guides", "Icon: Guides"], ["calendar", "Icon: Calendar"],
  ["packages", "Icon: Packages"], ["media", "Icon: Media"], ["downloads", "Icon: Downloads"], ["navigation", "Icon: Navigation"],
  ["taxonomy", "Icon: Taxonomy"], ["users", "Icon: Users"], ["network", "Icon: Network"], ["mail", "Icon: Mail"], ["reading", "Icon: Reading"],
] as const satisfies readonly (readonly [DeskIconName, keyof typeof typesMessages])[];

/** Below Media (10) and above Editorial (25), as WordPress places Pages and custom types. */
export const defaultTypeMenuOrder = 20;
const articlesScreen = "articles";

const messageCache = new Map<string, DeskMessage>();

/** An operator's own label: shown as written in every desk language. */
function literal(text: string): DeskMessage {
  const cached = messageCache.get(`literal\0${text}`);
  if (cached) return cached;
  const message = {catalog: {[text]: text}, key: text};
  messageCache.set(`literal\0${text}`, message);
  return message;
}

/** A translated template around an operator's label ("All {label}"), as its own small catalog. */
function templated(key: "All {label}" | "Add new {label}", label: string): DeskMessage {
  const id = `${key}\0${label}`;
  const cached = messageCache.get(id);
  if (cached) return cached;
  const english = translateMessage("en", typesMessages, key, {label});
  const catalog = defineMessages({[english]: translateMessage("uk", typesMessages, key, {label})},
    {pl: {[english]: translateMessage("pl", typesMessages, key, {label})}});
  const message = {catalog, key: english};
  messageCache.set(id, message);
  return message;
}

export function typeMenuIcon(name: string | undefined): DeskIconName {
  return typeMenuIcons.find(([icon]) => icon === name)?.[0] ?? "articles";
}

export function menuTypes(types: readonly ContentType[]) {
  return types.filter(type => type.key !== reusableSectionType && !type.settings?.hide_from_menu)
    .sort((left, right) => left.label.localeCompare(right.label) || left.type_id.localeCompare(right.type_id));
}

export function typeMenu(_session: Session, {types = []}: DeskMenuContext): {sections: DeskMenuSectionDefinition[]; entries: DeskMenuEntry[]} {
  const sections: DeskMenuSectionDefinition[] = [];
  const entries: DeskMenuEntry[] = [];
  menuTypes(types).forEach((type, index) => {
    const settings = type.settings ?? {};
    const id = `type:${type.type_id}` as const;
    const plural = settings.plural_label || type.label;
    sections.push({id, label: literal(settings.menu_label || plural), icon: typeMenuIcon(settings.menu_icon),
      order: (settings.menu_position || defaultTypeMenuOrder) + index / 1000});
    entries.push({section: id, screen: articlesScreen, order: 10, path: "articles", query: {type: type.key}, exact: true,
      label: settings.all_items_label ? literal(settings.all_items_label) : templated("All {label}", plural)});
    entries.push({section: id, screen: articlesScreen, order: 20, path: "articles/new", query: {type: type.key}, exact: true,
      label: settings.add_new_label ? literal(settings.add_new_label) : templated("Add new {label}", type.label),
      visible: (_reader, {canCreate}) => canCreate});
  });
  return {sections, entries};
}
