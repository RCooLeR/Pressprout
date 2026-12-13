import type { ComponentType, ReactNode } from "react";

export interface ModulePackage {
  readonly ID: string;
  readonly Version: string;
  readonly Digest: string;
}
export interface ModuleBinding {
  readonly package: ModulePackage;
  readonly aggregates: readonly string[];
  readonly commands: readonly { id: string; aggregate: string }[];
}
export interface BackendManifest {
  readonly api: "pressprout.admin";
  readonly version: 1;
  readonly modules: readonly ModuleBinding[];
}
export type Labels = Readonly<Record<string, string>>;
export type WidgetKind = "text" | "boolean";
export interface WidgetDefinition {
  readonly id: string;
  readonly version: 1;
  readonly kind: WidgetKind;
}
export interface ViewDefinition {
  readonly id: string;
  readonly version: 1;
  readonly title: Labels;
  readonly messages?: Readonly<Record<string, Labels>>;
  readonly aggregates: readonly string[];
  readonly commands: readonly string[];
  readonly readOnly?: boolean;
}
/** The Desk's own outline icons by name. A section names one; an extension never supplies markup or a URL. */
export type DeskIconName =
  | "plus"
  | "overview"
  | "analytics"
  | "articles"
  | "media"
  | "downloads"
  | "packages"
  | "trash"
  | "reviews"
  | "contributions"
  | "calendar"
  | "quality"
  | "seo"
  | "guides"
  | "navigation"
  | "reading"
  | "options"
  | "taxonomy"
  | "themes"
  | "redirects"
  | "types"
  | "users"
  | "mail"
  | "diagnostics"
  | "security"
  | "network"
  | "external"
  | "menu"
  | "signOut"
  | "close"
  | "sun"
  | "moon"
  | "search"
  | "sparkles"
  | "folder"
  | "tag"
  | "key"
  | "bot"
  | "inbox"
  | "backup"
  | "palette"
  | "layout"
  | "alertTriangle"
  | "checkCircle"
  | "info"
  | "fileExport"
  | "fileImport"
  | "pageTree"
  | "sections"
  | "lock"
  | "plug"
  | "list"
  | "sliders"
  | "shield"
  | "wand";
/** A top-level Desk menu section of the extension's own, in place of Tools. */
export interface ExtensionSection {
  /** The menu label by desk locale, with an English fallback; at most 64 characters each. */
  readonly title: Labels;
  /** Defaults to "plug". */
  readonly icon?: DeskIconName;
  /**
   * Position among the top-level sections, from 1 to 999: 2 Overview, 3 Analytics, 5 Articles, 75 Tools,
   * 80 Settings, 95 Network. Defaults to 100, after the built-in sections.
   */
  readonly order?: number;
}
export interface ExtensionDefinition {
  readonly owner: ModulePackage;
  readonly widgets: readonly WidgetDefinition[];
  readonly views: readonly ViewDefinition[];
  /** Lists the views, in declared order, in a section of their own instead of under Tools. */
  readonly section?: ExtensionSection;
}
export interface ExtensionManifest {
  readonly api: "pressprout.admin";
  readonly version: 1;
  readonly extensions: readonly ExtensionDefinition[];
}

export interface WidgetCommon {
  readonly inputId: string;
  readonly labelledBy: string;
  readonly describedBy?: string;
  readonly required: boolean;
  readonly invalid: boolean;
  readonly readOnly: boolean;
  readonly disabled: boolean;
  readonly busy: boolean;
  readonly deskLocale: string;
  readonly contentLocale?: string;
  readonly direction: "ltr" | "rtl";
  readonly access: { readonly read: boolean; readonly write: boolean };
  readonly reportValidity: (message: string) => void;
}
export interface TextWidgetProps extends WidgetCommon {
  readonly kind: "text";
  readonly value: string;
  readonly onChange: (value: string) => void;
}
export interface BooleanWidgetProps extends WidgetCommon {
  readonly kind: "boolean";
  readonly value: boolean;
  readonly onChange: (value: boolean) => void;
}
export type WidgetImplementation = { kind: "text"; render: ComponentType<TextWidgetProps> } | {
  kind: "boolean";
  render: ComponentType<BooleanWidgetProps>;
};

export interface AggregateRecord {
  readonly recordId: string;
  readonly version: string;
  readonly privateData: unknown;
  readonly publicData: unknown;
}
export interface AggregateListItem {
  readonly recordId: string;
  readonly version: string;
  readonly publicData: unknown;
}
export interface AggregateListPage {
  readonly items: readonly AggregateListItem[];
  readonly nextCursor?: string;
}
export interface CommandReceipt {
  readonly requestId: string;
  readonly recordId: string;
  readonly version: string;
  readonly purged: boolean;
  readonly command: string;
  readonly package: ModulePackage;
}
export interface CommandRequest {
  readonly recordId: string;
  readonly requestId: string;
  readonly expectedVersion: string;
  readonly payload: unknown;
}
export interface ViewClient {
  list(aggregate: string, options?: { limit?: number; after?: string }, signal?: AbortSignal): Promise<AggregateListPage>;
  read(aggregate: string, recordId: string, signal?: AbortSignal): Promise<AggregateRecord>;
  run(command: string, request: CommandRequest, signal?: AbortSignal): Promise<CommandReceipt>;
}
export interface ViewDraft {
  readonly value: unknown;
  readonly dirty: boolean;
  /** Data stays in bounded memory, owned by this exact site/actor/view/package. */
  replace(value: unknown, options?: { dirty?: boolean }): void;
  clear(): void;
}
export interface AdminViewProps {
  readonly owner: ModulePackage;
  readonly viewId: string;
  readonly rest: string;
  readonly deskLocale: string;
  readonly direction: "ltr" | "rtl";
  readonly access: { readonly read: boolean; readonly write: boolean };
  readonly readOnly: boolean;
  readonly busy: boolean;
  readonly draft: ViewDraft;
  readonly client: ViewClient;
  readonly t: (key: string) => string;
  readonly navigate: (viewId: string) => void;
  /** A bounded busy lease. Host cleanup and errors always release it. */
  readonly setBusy: (busy: boolean) => void;
}
export interface DeskOptions {
  readonly manifest?: ExtensionManifest;
  readonly widgets?: Readonly<Record<string, WidgetImplementation>>;
  readonly views?: Readonly<Record<string, ComponentType<AdminViewProps>>>;
}
interface WidgetInputCommon {
  id: string;
  version?: 1;
  label: string;
  help?: string;
  required?: boolean;
  invalid?: boolean;
  readOnly?: boolean;
  disabled?: boolean;
  hidden?: boolean;
  contentLocale?: string;
}
export type AdminWidgetInput =
  & WidgetInputCommon
  & ({ kind: "text"; value: string; onChange: (value: string) => void } | {
    kind: "boolean";
    value: boolean;
    onChange: (value: boolean) => void;
  });

export declare function mountDesk(root: HTMLElement, options?: DeskOptions): Promise<() => void>;
export declare function AdminWidget(props: AdminWidgetInput): ReactNode;
export declare function newID(): string;
