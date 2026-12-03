export type Item = {
  id: string;
  locale: string;
  title: string;
  excerpt: string;
  canonical_url: string;
  published_at: string;
};
export type Run = {
  text: string;
  href?: string;
  break?: boolean;
  bold?: boolean;
  italic?: boolean;
  strike?: boolean;
  code?: boolean;
  superscript?: boolean;
  subscript?: boolean;
  target?: string;
};
export type List = {
  ordered: boolean;
  start?: number;
  reversed?: boolean;
  type?: "1" | "a" | "A" | "i" | "I";
  items: { runs: Run[]; list?: List }[];
};
export type Block = {
  type: string;
  text?: string;
  level?: number;
  paragraphs?: Run[][];
  list?: List;
  image?: { url: string; width: number; height: number };
  alt?: string;
  caption?: string;
  decorative?: boolean;
};
export type Article = Item & {
  body: {
    format: string;
    version: number;
    blocks: Block[];
    incomplete: boolean;
  };
  fields: Record<string, unknown>;
  translations: { locale: string; url: string }[];
  posts_page: boolean;
  featured_image?: unknown;
};
export type Nav = {
  label: string;
  url?: string;
  group?: boolean;
  new_tab?: boolean;
  rel?: string;
  children?: Nav[];
};
export type Site = { site_title: string; tagline: string };
export type Page = { items: Item[]; next_cursor?: string };
export type ContentType = { selector: string; label: string };

export async function publicTypes(base: string, locale: string, signal: AbortSignal): Promise<ContentType[]> {
  const types: ContentType[] = [];
  let after = "";
  do {
    const params: Record<string, string> = { locale, limit: "50" };
    if (after) params.after = after;
    const page = await read<{ items: ContentType[]; next_cursor?: string }>(base, api("types", params), signal);
    types.push(...page.items);
    after = page.next_cursor || "";
  } while (after);
  return types;
}

export function contentPath(locale: string, q: string, type: string, after = ""): string {
  const params: Record<string, string> = { locale, limit: "12" };
  if (q) {
    params.q = q;
    if (type) params.type = type;
  }
  if (after) params.after = after;
  return api(q ? "search" : "content", params);
}

declare global {
  interface Window {
    PRESSPROUT_PUBLIC_ORIGIN?: string;
  }
}
export function origin(value: string | undefined): string {
  if (!value) throw new Error("Missing public origin");
  const u = new URL(value);
  if (
    !(["http:", "https:"].includes(u.protocol)) || u.username || u.password ||
    u.pathname !== "/" || u.search || u.hash
  ) throw new Error("Invalid public origin");
  return u.origin;
}
export function link(
  value: string | undefined,
  base: string,
): string | undefined {
  if (!value) return undefined;
  try {
    const u = new URL(value, base);
    if (!["http:", "https:"].includes(u.protocol) || u.username || u.password) {
      return undefined;
    }
    return u.href;
  } catch {
    return undefined;
  }
}
export function localPath(
  value: string | undefined,
  base: string,
): string | undefined {
  const safe = link(value, base);
  if (!safe) return undefined;
  const u = new URL(safe);
  if (u.origin !== base || u.search || u.hash) return undefined;
  return u.pathname;
}
export async function read<T>(
  base: string,
  path: string,
  signal: AbortSignal,
): Promise<T> {
  const u = new URL(path, base);
  if (u.origin !== base || !u.pathname.startsWith("/_pressprout/api/v1/")) {
    throw new Error("Invalid API URL");
  }
  const response = await fetch(u, {
    credentials: "omit",
    redirect: "error",
    signal,
  });
  if (!response.ok) throw new Error(`HTTP ${response.status}`);
  return await response.json() as T;
}
export function api(path: string, params: Record<string, string>): string {
  return `/_pressprout/api/v1/${path}?${new URLSearchParams(params)}`;
}
