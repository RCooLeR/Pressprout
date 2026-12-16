import { canonicalJSON, parseJSON, writeJSON } from "./api";
import type { DeskMenuEntry, DeskMenuSectionDefinition, DeskSectionId } from "./desk/registry";
import type { DeskIconName, DeskOptions, ExtensionDefinition, ModulePackage, ViewDefinition } from "./sdk-public";

export const moduleName = /^[a-z][a-z0-9-]*(\.[a-z][a-z0-9-]*)+$/;
export const canonicalUUID = /^[a-f0-9]{8}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{12}$/;
const version = /^(0|[1-9][0-9]{0,8})\.(0|[1-9][0-9]{0,8})\.(0|[1-9][0-9]{0,8})$/;
const encoder = new TextEncoder();
export function packageEqual(a: ModulePackage | undefined, b: ModulePackage | undefined) {
  return !!a && !!b && a.ID === b.ID && a.Version === b.Version && a.Digest === b.Digest;
}
export function validPackage(pkg: ModulePackage) {
  return moduleName.test(pkg.ID) && pkg.ID.length <= 48 && !pkg.ID.startsWith("core.") && version.test(pkg.Version) &&
    /^[a-f0-9]{64}$/.test(pkg.Digest);
}
export function viewPath(id: string) {
  return "extensions/" + id.replaceAll(".", "/");
}
export function labelFor(labels: Readonly<Record<string, string>>, locale: string) {
  return labels[locale] ?? labels[locale.split("-")[0]] ?? labels.en ?? Object.values(labels)[0] ?? "";
}
// Every public icon name; the compiler keeps this list and the public union equal.
const deskIcons: Readonly<Record<DeskIconName, true>> = {
  plus: true,
  overview: true,
  analytics: true,
  articles: true,
  media: true,
  downloads: true,
  packages: true,
  trash: true,
  reviews: true,
  contributions: true,
  calendar: true,
  quality: true,
  seo: true,
  guides: true,
  navigation: true,
  reading: true,
  options: true,
  taxonomy: true,
  themes: true,
  redirects: true,
  types: true,
  users: true,
  mail: true,
  diagnostics: true,
  security: true,
  network: true,
  external: true,
  menu: true,
  signOut: true,
  close: true,
  sun: true,
  moon: true,
  search: true,
  sparkles: true,
  folder: true,
  tag: true,
  key: true,
  bot: true,
  inbox: true,
  backup: true,
  palette: true,
  layout: true,
  alertTriangle: true,
  checkCircle: true,
  info: true,
  fileExport: true,
  fileImport: true,
  pageTree: true,
  sections: true,
  lock: true,
  plug: true,
  list: true,
  sliders: true,
  shield: true,
  wand: true,
};
export const defaultSectionIcon: DeskIconName = "plug";
export const defaultSectionOrder = 100;

/**
 * Where an extension's views sit in the Desk menu: in declared order in a top-level section of its
 * own ("ext:<owner ID>") when the extension declares one, else under Tools. Entries carry no label,
 * so the menu shows each view's title.
 */
export function extensionMenu(extension: ExtensionDefinition, locale: string): {
  sections: DeskMenuSectionDefinition[];
  entries: DeskMenuEntry[];
} {
  if (!extension.section) {
    return {
      sections: [],
      entries: extension.views.map((view, index) => ({ section: "tools", screen: view.id, order: 50 + index })),
    };
  }
  const id: DeskSectionId = `ext:${extension.owner.ID}`, label = labelFor(extension.section.title, locale);
  return {
    sections: [{
      id,
      label: { catalog: { [label]: label }, key: label },
      icon: extension.section.icon ?? defaultSectionIcon,
      order: extension.section.order ?? defaultSectionOrder,
    }],
    entries: extension.views.map((view, index) => ({ section: id, screen: view.id, order: 10 * (index + 1) })),
  };
}

export class ExtensionProblem extends Error {
  constructor(
    readonly code:
      | "unauthorized"
      | "forbidden"
      | "module-changed"
      | "conflict"
      | "rejected"
      | "public-view-too-large"
      | "timeout"
      | "aborted"
      | "invalid"
      | "unavailable"
      | "undeclared-operation"
      | "busy",
    message = code,
  ) {
    super(message);
  }
}

export function validateOptions(options: DeskOptions) {
  const manifest = options.manifest ?? { api: "pressprout.admin", version: 1, extensions: [] };
  if (manifest.api !== "pressprout.admin" || manifest.version !== 1 || manifest.extensions.length > 32) {
    throw new Error("Unsupported admin extension manifest.");
  }
  const owners = new Set<string>(), ids = new Set<string>();
  let labelBytes = 0;
  const closed = (value: object, keys: string[]) => {
    if (Object.keys(value).some((key) => !keys.includes(key))) throw new Error("Unsupported admin metadata member.");
  };
  const labels = (value: Readonly<Record<string, string>>, maximum: number) => {
    if (!value.en || Object.keys(value).length > 30) throw new Error("A bounded English label fallback is required.");
    for (const [locale, text] of Object.entries(value)) {
      if (
        locale.length > 32 || Intl.getCanonicalLocales(locale)[0] !== locale || typeof text !== "string" || !text ||
        text.length > maximum
      ) {
        throw new Error("Invalid admin label locale or length.");
      }
      labelBytes += encoder.encode(locale + text).length;
      if (labelBytes > 128 << 10) throw new Error("Admin labels exceed their metadata bound.");
    }
  };
  closed(manifest, ["api", "version", "extensions"]);
  const validID = (id: string, owner: string) =>
    moduleName.test(id) && id.startsWith(owner + ".") && id.length <= 96 && !ids.has(id);
  for (const extension of manifest.extensions) {
    closed(extension, ["owner", "widgets", "views", "section"]);
    closed(extension.owner, ["ID", "Version", "Digest"]);
    if (
      !validPackage(extension.owner) || owners.has(extension.owner.ID) || extension.widgets.length > 32 ||
      extension.views.length > 16
    ) throw new Error("Invalid admin extension owner or declaration bounds.");
    owners.add(extension.owner.ID);
    const section: unknown = extension.section;
    if (section !== undefined) {
      const title = (section as { title?: unknown } | null)?.title;
      if (
        !section || typeof section !== "object" || Array.isArray(section) || !title || typeof title !== "object" ||
        Array.isArray(title)
      ) throw new Error("Invalid admin section declaration.");
      closed(section, ["title", "icon", "order"]);
      labels(title as Readonly<Record<string, string>>, 64);
      const { icon, order } = section as { icon?: unknown; order?: unknown };
      if (
        icon !== undefined && (typeof icon !== "string" || !Object.hasOwn(deskIcons, icon)) ||
        order !== undefined && (typeof order !== "number" || !Number.isFinite(order) || order < 1 || order > 999)
      ) throw new Error("Invalid admin section icon or order.");
    }
    for (const widget of extension.widgets) {
      closed(widget, ["id", "version", "kind"]);
      if (
        !validID(widget.id, extension.owner.ID) || widget.version !== 1 || !["text", "boolean"].includes(widget.kind)
      ) throw new Error("Invalid admin widget declaration.");
      ids.add(widget.id);
      const implementation = options.widgets?.[widget.id];
      if (implementation && implementation.kind !== widget.kind) {
        throw new Error("Widget implementation kind differs from its declaration.");
      }
    }
    for (const view of extension.views) {
      closed(view, ["id", "version", "title", "messages", "aggregates", "commands", "readOnly"]);
      if (
        !validID(view.id, extension.owner.ID) || view.version !== 1 || !view.title.en || view.title.en.length > 256 ||
        view.aggregates.length > 8 || view.commands.length > 32
      ) throw new Error("Invalid admin view declaration.");
      labels(view.title, 256);
      if (view.readOnly !== undefined && typeof view.readOnly !== "boolean") {
        throw new Error("Invalid view access declaration.");
      }
      if (Object.keys(view.messages ?? {}).length > 128) throw new Error("Too many admin view messages.");
      for (const [key, messages] of Object.entries(view.messages ?? {})) {
        if (!/^[a-z][a-z0-9-]{0,63}$/.test(key)) throw new Error("Invalid view message key.");
        labels(messages, 512);
      }
      if (
        new Set(view.aggregates).size !== view.aggregates.length || new Set(view.commands).size !== view.commands.length
      ) throw new Error("Repeated view operation declaration.");
      ids.add(view.id);
      for (const operation of [...view.aggregates, ...view.commands]) {
        if (!moduleName.test(operation) || !operation.startsWith(extension.owner.ID + ".")) {
          throw new Error("Invalid view operation declaration.");
        }
      }
    }
  }
  for (const id of Object.keys(options.widgets ?? {})) {
    if (!manifest.extensions.some((extension) => extension.widgets.some((widget) => widget.id === id))) {
      throw new Error("Undeclared widget implementation.");
    }
  }
  for (const id of Object.keys(options.views ?? {})) {
    if (!manifest.extensions.some((extension) => extension.views.some((view) => view.id === id))) {
      throw new Error("Undeclared view implementation.");
    }
  }
  // Own metadata, not mutable references supplied by a component registry.
  const copy = parseJSON(writeJSON(manifest)) as typeof manifest;
  function freezeMetadata(value: object) {
    for (const child of Object.values(value)) if (child && typeof child === "object") freezeMetadata(child);
    Object.freeze(value);
  }
  freezeMetadata(copy);
  return copy;
}

export interface ScopedIdentity {
  siteId: string;
  actorId: string;
}
export interface ActiveModule {
  package: ModulePackage;
  generation: string;
  aggregates: string[];
  commands: { id: string; aggregate: string }[];
}
export interface UIState {
  siteId: string;
  actorId: string;
  modules: ActiveModule[];
}
interface DraftEntry {
  text: string;
  dirty: boolean;
}
export class ScopedDrafts {
  private values = new Map<string, DraftEntry>();
  private listeners = new Set<() => void>();
  readonly maxEntries = 16;
  readonly maxEntryBytes = 256 << 10;
  readonly maxBytes = 4 << 20;
  key(identity: ScopedIdentity, owner: ModulePackage, view: string) {
    return [identity.siteId, identity.actorId, owner.ID, owner.Version, owner.Digest, view].join("/");
  }
  get(key: string) {
    const entry = this.values.get(key);
    return { value: entry ? parseJSON(entry.text) : null, dirty: entry?.dirty ?? false };
  }
  set(key: string, value: unknown, dirty = true) {
    const text = writeJSON(value), size = encoder.encode(text).length;
    if (size > this.maxEntryBytes || !this.values.has(key) && this.values.size >= this.maxEntries) {
      throw new Error("Extension draft memory limit reached. Existing drafts were preserved.");
    }
    let total = size;
    for (const [other, entry] of this.values) if (other !== key) total += encoder.encode(entry.text).length;
    if (total > this.maxBytes) throw new Error("Extension draft memory limit reached. Existing drafts were preserved.");
    const prior = this.values.get(key);
    if (prior?.text === text && prior.dirty === dirty) return;
    this.values.set(key, { text, dirty });
    this.notify();
  }
  clear(key: string) {
    if (this.values.delete(key)) this.notify();
  }
  anyDirty() {
    return [...this.values.values()].some((entry) => entry.dirty);
  }
  subscribe(listener: () => void) {
    this.listeners.add(listener);
    return () => {
      this.listeners.delete(listener);
    };
  }
  dispose() {
    this.values.clear();
    this.notify();
    this.listeners.clear();
  }
  private notify() {
    for (const listener of this.listeners) listener();
  }
}

export function operationAllowed(
  extension: ExtensionDefinition,
  view: ViewDefinition,
  active: ActiveModule | undefined,
  id: string,
  command: boolean,
) {
  if (!packageEqual(extension.owner, active?.package)) return false;
  return command
    ? view.commands.includes(id) &&
      !!active?.commands.some((operation) => operation.id === id && view.aggregates.includes(operation.aggregate))
    : view.aggregates.includes(id) && !!active?.aggregates.includes(id);
}
export function packageHeader(owner: ModulePackage) {
  return `${owner.ID}@${owner.Version}#${owner.Digest}`;
}
export function exactVersion(value: unknown) {
  const text = typeof value === "string" ? value : writeJSON(value);
  if (!/^(0|[1-9]\d{0,18})$/.test(text) || BigInt(text) > (1n << 63n) - 1n) throw new ExtensionProblem("invalid");
  return text;
}
