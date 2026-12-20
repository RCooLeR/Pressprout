import {api} from "../api";

/** Read a catalog used for local grouping or search. An incomplete catalog must not look complete. */
export async function catalogPages<T>(path: string, signal?: AbortSignal): Promise<T[]> {
  const items: T[] = [];
  for await (const page of catalogResponses<{items: T[]}>(path, signal, 100)) {
    for (const item of page.items) items.push(item);
  }
  return items;
}

/** Yield complete response shapes so consumers can also combine metadata across pages. */
export async function* catalogResponses<T>(path: string, signal?: AbortSignal, limit?: number) {
  const cursors = new Set<string>();
  const query = new URLSearchParams();
  if (limit !== undefined) query.set("limit", String(limit));
  for (;;) {
    signal?.throwIfAborted();
    const page = await api<T & {next?: string}>(query.size ? `${path}?${query}` : path, "GET", undefined, undefined, signal);
    yield page;
    if (!page.next) return;
    if (cursors.has(page.next)) throw new Error("Repeated catalog cursor.");
    cursors.add(page.next);
    query.set("after", page.next);
  }
}
