// The names the desk shows for a content type. An operator's own labels (type settings) are shown
// as written in every desk language. The built-in Post and Page types have no site labels of their
// own, so the desk names them in its language ("Сторінки", "Усі сторінки") until an operator sets some.
import type {ContentType} from "../../api";
import {useMessages} from "../../desk-language";
import {typesMessages} from "./types-messages";
import type {TypesMessage} from "./types-messages";

const builtInLabels = {
  post: {singular: "Post", plural: "Posts", all: "All posts", add: "Add new post", edit: "Edit post", create: "New post"},
  page: {singular: "Page", plural: "Pages", all: "All pages", add: "Add new page", edit: "Edit page", create: "New page"},
} as const satisfies Record<string, Record<string, TypesMessage>>;

type LabelType = Pick<ContentType, "key" | "label" | "namespace" | "settings">;

/** The built-in labels of core/post and core/page, or undefined for other types. */
export function builtInTypeLabels(type: Pick<ContentType, "key" | "namespace">) {
  return (type.namespace ?? "core") === "core" && Object.hasOwn(builtInLabels, type.key)
    ? builtInLabels[type.key as keyof typeof builtInLabels] : undefined;
}

export interface TypeLabels {
  singular: string;
  plural: string;
  allItems: string;
  addNew: string;
  /** The editor heading for an existing article of this type. */
  edit: string;
  /** The editor heading for a new article of this type. */
  create: string;
}

/** The labels of a content type in the desk language; see the file comment. */
export function useTypeLabels() {
  const t = useMessages(typesMessages);
  return (type: LabelType): TypeLabels => {
    const settings = type.settings ?? {};
    const own = builtInTypeLabels(type);
    const singular = settings.singular_label || (own && type.label === own.singular ? t(own.singular) : type.label);
    const plural = settings.plural_label || (own ? t(own.plural) : type.label);
    return {
      singular,
      plural,
      allItems: settings.all_items_label || (own && !settings.plural_label ? t(own.all) : t("All {label}", {label: plural})),
      addNew: settings.add_new_label || (own && !settings.singular_label ? t(own.add) : t("Add new {label}", {label: singular})),
      edit: own && !settings.singular_label ? t(own.edit) : t("Edit {label}", {label: singular}),
      create: own && !settings.singular_label ? t(own.create) : t("New {label}", {label: singular}),
    };
  };
}
