import {api, APIError, errorText} from "../../../api";
import type {Article} from "../../../api";
import {defaultArticlePath, libraryState} from "./library-api";
import type {LibraryItem, PathContext} from "./library-api";

// Writes behind the list's row actions, quick edit and bulk actions. Each one uses the article
// endpoints the editor uses, with the version the list read, so a change made elsewhere since
// then fails as a conflict instead of being overwritten. Bulk actions run one article at a time
// and report each failure, so a partial result is never hidden.

export const pendingMessage = "Manage the pending schedule in Edit.";
export const termLimitMessage = "term-limit";
export const skippedMessage = "Skipped. Manage the pending schedule in Edit before making this article private.";
export const conflictMessage = "The article changed. Reload the list and try again.";

export interface ActionFailure {item: LibraryItem; reason: string}
export interface ActionResult {done: LibraryItem[]; failed: ActionFailure[]}

/** A failure the reader can act on: conflicts get one message, other problems keep the server's. */
export function failureReason(error: unknown): string {
  return error instanceof APIError && [404, 409, 412].includes(error.status) ? conflictMessage : errorText(error);
}

// done holds each article as the action left it, so a follow-up (restoring what was just moved
// to Trash) uses the current version.
async function each(items: readonly LibraryItem[], action: (item: LibraryItem) => Promise<LibraryItem | void>): Promise<ActionResult> {
  const result: ActionResult = {done: [], failed: []};
  for (const item of items) {
    try {
      result.done.push(await action(item) ?? item);
    } catch (error) {
      result.failed.push({item, reason: failureReason(error)});
    }
  }
  return result;
}

export const ownershipMessages = [
  "Complete the pending review before changing the owner.",
  "This account already owns the article.",
  "Check that the new owner can edit content in this language.",
] as const;

export function transferOwnership(items: readonly LibraryItem[], ownerID: string) {
  return each(items, async item => {
    await api<void>(`/content/${item.content_id}/owner`, "PUT", {owner_id: ownerID}, item.version);
  });
}

export function retagDrafts(items: readonly LibraryItem[], tag: string, add: boolean, limit?: number) {
  return each(items, async item => {
    const path = `/content/${item.content_id}`;
    const article = await api<Article>(path);
    if (article.version !== item.version) throw new APIError(412, conflictMessage);
    const terms = article.term_ids ?? [];
    if (terms.includes(tag) === add) return item;
    if (add && limit !== undefined && new Set(terms).size >= limit) throw new Error(termLimitMessage);
    const saved = await api<Article>(path, "PUT", {
      title: article.title, slug: article.slug, body: article.body, values: article.values,
      term_ids: add ? [...terms, tag] : terms.filter(id => id !== tag),
    }, item.version);
    return {...item, version: saved.version, draft_revision: saved.draft_revision};
  });
}

export function trashArticles(items: readonly LibraryItem[]) {
  return each(items, async item => {
    const updated = await api<Article>(`/content/${item.content_id}/trash`, "PUT", undefined, item.version);
    return {...item, version: updated.version, trashed: true, published_revision: undefined, visibility: undefined, scheduled_at: undefined, schedule_generation: undefined};
  });
}

export function restoreArticles(items: readonly LibraryItem[]) {
  return each(items, async item => {
    const updated = await api<Article>(`/content/${item.content_id}/trash`, "DELETE", undefined, item.version);
    return {...item, content_id: updated.content_id || item.content_id, version: updated.version, trashed: false};
  });
}

interface Schedule {generation: number; state: string}

async function readSchedule(id: string) {
  try { return await api<Schedule>(`/content/${id}/schedule`); }
  catch (error) { if (error instanceof APIError && error.status === 404) return; throw error; }
}

export type StatusTarget = "published" | "private" | "draft";

/**
 * Moves one article to a status. Draft withdraws the publication and cancels a pending schedule.
 * Published and Private publish the latest draft of an article that is not live, at its path or
 * the one its type suggests; a live article keeps its live revision and changes only its visibility, so a
 * draft still in progress never goes live from a bulk action.
 */
async function applyStatus(item: LibraryItem, target: StatusTarget, paths: PathContext, version = item.version): Promise<number> {
  if (target === "draft") {
    const updated = await api<Article>(`/content/${item.content_id}/publication`, "DELETE",
      {draft_schedule_generation: item.schedule_generation ?? 0}, version);
    return updated.version;
  }
  // Schedule changes do not bump the article version. Check even when the list showed no schedule.
  if (target === "private" && (item.scheduled_at || (await readSchedule(item.content_id))?.state === "pending")) {
    throw new Error(skippedMessage);
  }
  const visibility = target === "published" ? "public" : "private";
  if (item.published_revision && item.visibility === visibility) return version;
  const revision = item.published_revision || item.draft_revision;
  const updated = await api<Article>(`/content/${item.content_id}/publication`, "POST",
    {revision, path: defaultArticlePath(item, paths), visibility}, version);
  if (target === "private" && (await readSchedule(item.content_id))?.state === "pending") throw new Error(pendingMessage);
  return updated.version;
}

export function setArticleStatus(items: readonly LibraryItem[], target: StatusTarget, paths: PathContext) {
  return each(items, async item => ({...item, version: await applyStatus(item, target, paths)}));
}

export interface QuickEditChanges {
  title: string;
  slug: string;
  status: StatusTarget | "scheduled" | "unchanged";
  /** The publication instant for Scheduled. */
  dueAt?: Date;
  timezone: string;
  /** For a live article: publish the latest draft, including this edit. */
  publishDraft: boolean;
}

export interface PartialEdit {revision: number; reason: string}

/** Saves a quick edit: title and slug as a new draft revision, then the chosen status. */
export async function quickEditArticle(item: LibraryItem, changes: QuickEditChanges, paths: PathContext): Promise<PartialEdit | undefined> {
  let version = item.version;
  let draftRevision = item.draft_revision;
  let slug = item.slug ?? "";
  const edited = changes.title !== item.title || changes.slug !== slug;
  if (edited) {
    const article = await api<Article>(`/content/${item.content_id}`);
    if (article.version !== item.version) throw new APIError(412, conflictMessage);
    const saved = await api<Article>(`/content/${item.content_id}`, "PUT",
      {title: changes.title, slug: changes.slug, body: article.body, values: article.values, term_ids: article.term_ids ?? []}, article.version);
    version = saved.version;
    draftRevision = saved.draft_revision;
    slug = saved.slug ?? changes.slug;
  }
  if (changes.status === "unchanged" || item.scheduled_at) return;
  try {
    await changeQuickStatus({...item, version, draft_revision: draftRevision, slug}, changes, paths);
  } catch (error) {
    if (!edited) throw error;
    return {revision: draftRevision, reason: failureReason(error)};
  }
}

async function changeQuickStatus(item: LibraryItem, changes: QuickEditChanges, paths: PathContext) {
  const {version, draft_revision: draftRevision} = item;
  const state = libraryState(item);
  if (changes.status === "scheduled") {
    if (!changes.dueAt) throw new Error("Choose a valid future time in your local time zone.");
    const schedule = await readSchedule(item.content_id);
    if (schedule?.state === "pending") throw new Error(pendingMessage);
    const live = item.published_revision && item.generation ?
      {action: "replace", expected_public_revision: item.published_revision, expected_publication_generation: item.generation} :
      {action: "publish"};
    await api(`/content/${item.content_id}/schedule`, "PUT", {...live, due_at: changes.dueAt.toISOString(), timezone: changes.timezone,
      expected_generation: schedule?.generation ?? 0, revision: draftRevision, path: defaultArticlePath(item, paths),
      visibility: item.visibility === "private" ? "private" : "public"}, version);
    return;
  }
  if (changes.status === "draft") {
    if (state !== "draft") await applyStatus(item, "draft", paths, version);
    return;
  }
  if (changes.status === "private" && (await readSchedule(item.content_id))?.state === "pending") throw new Error(pendingMessage);
  const visibility = changes.status === "published" ? "public" : "private";
  const live = !!item.published_revision;
  const ahead = draftRevision !== (item.published_revision ?? 0);
  // A live article republishes only when asked to or when its visibility changes; then the
  // latest draft goes live if the reader chose to publish it, otherwise the live revision stays.
  if (live && item.visibility === visibility && !(changes.publishDraft && ahead)) return;
  const revision = !live || changes.publishDraft ? draftRevision : item.published_revision as number;
  await api<Article>(`/content/${item.content_id}/publication`, "POST", {revision, path: defaultArticlePath(item, paths), visibility}, version);
}

/** What a permanent deletion removed besides the article. */
export interface PurgeRecord {content_id: string; menu_items?: number; revoked_packages?: number}

/** Why a permanent deletion was refused: the server explains a block; other refusals read as usual. */
export function purgeFailureReason(error: unknown, blocked: string): string {
  if (error instanceof APIError && (error.payload as {type?: string} | undefined)?.type?.endsWith(":content-purge-blocked")) return blocked;
  return failureReason(error);
}

/**
 * Deletes trashed articles permanently, one at a time, with the version the list read. Each
 * done item carries the purge record's menu item count.
 */
export async function purgeArticles(items: readonly LibraryItem[], blocked: string): Promise<ActionResult & {menuItems: number}> {
  const result: ActionResult & {menuItems: number} = {done: [], failed: [], menuItems: 0};
  for (const item of items) {
    try {
      const record = await api<PurgeRecord>(`/content/${item.content_id}`, "DELETE", undefined, item.version);
      result.menuItems += record?.menu_items ?? 0;
      result.done.push(item);
    } catch (error) {
      result.failed.push({item, reason: purgeFailureReason(error, blocked)});
    }
  }
  return result;
}
