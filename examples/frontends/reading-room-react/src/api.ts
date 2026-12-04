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
  options?: { observe?: (response: Response) => void; followCanonical?: boolean },
): Promise<T> {
  let u = new URL(path, base);
  const initialPath = u.pathname;
  for (let redirects = 0; ; redirects++) {
    if (u.origin !== base || u.username || u.password || u.hash || !u.pathname.startsWith("/_pressprout/api/v1/")) {
      throw new Error("Invalid API URL");
    }
    const response = await fetch(u, {
      credentials: "omit", redirect: options?.followCanonical ? "manual" : "error", signal,
    });
    if (options?.followCanonical && [301, 302, 307, 308].includes(response.status)) {
      const location = response.headers.get("Location");
      await response.body?.cancel();
      if (!location || redirects >= 3) throw new Error("Invalid canonical redirect");
      u = new URL(location, u);
      if (u.pathname !== initialPath || !["/_pressprout/api/v1/content/resolve", "/_pressprout/api/v1/content/collections"].includes(initialPath)) {
        throw new Error("Invalid canonical redirect");
      }
      continue;
    }
    if (!response.ok) { await response.body?.cancel(); throw new PublicAPIError(response.status); }
    options?.observe?.(response);
    if (!options) return await response.json() as T;
    const reader = response.body?.getReader();
    if (!reader) throw new Error("Missing public JSON body");
    const chunks: Uint8Array[] = []; let size = 0;
    for (;;) {
      const { done, value } = await reader.read(); if (done) break;
      size += value.byteLength;
      if (size > 16 * 1024 * 1024) { await reader.cancel(); throw new Error("Public JSON response too large"); }
      chunks.push(value);
    }
    const body = new Uint8Array(size); let offset = 0;
    for (const chunk of chunks) { body.set(chunk, offset); offset += chunk.byteLength; }
    return JSON.parse(new TextDecoder().decode(body)) as T;
  }
}
export function api(path: string, params: Record<string, string>): string {
  return `/_pressprout/api/v1/${path}?${new URLSearchParams(params)}`;
}

export class PublicAPIError extends Error {
  readonly status: number;
  constructor(status: number) { super(`HTTP ${status}`); this.status = status; }
}
