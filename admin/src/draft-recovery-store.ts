import type {Session} from "./api";

export interface RecoveryEdits {
  title?: string; slug?: string; locale?: string; body?: string; values?: string;
  termIDs?: string; layoutKey?: string; featuredImage?: string;
}

export interface RecoveryCopy {
  id: string;
  account: string;
  scope: string;
  saved: number;
  ancestors?: {id: string; saved: number}[];
  version: string;
  revision: string;
  locale: string;
  typeID: string;
  edits: RecoveryEdits;
  overrides: Record<string, string>;
  bytes: number;
}

const maxAge = 7 * 24 * 60 * 60 * 1000;
const maxCopies = 24;
const maxBytes = 32 * 1024 * 1024;
const maxCopyBytes = 12 * 1024 * 1024;
const uuid = /^[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12}$/i;
const copyStore = "copies";
const epochStore = "epochs";
const catalogStore = "catalog";
const scopeIndex = "scope";
type CopySummary = Pick<RecoveryCopy, "id" | "account" | "scope" | "saved" | "bytes">;

export function recoveryAccount(session: Session): string {
  const {site_id, user_id} = session;
  return site_id && user_id && uuid.test(site_id) && uuid.test(user_id) ? site_id + "/" + user_id : "";
}

export function newRecoveryID(): string {
  return Array.from(crypto.getRandomValues(new Uint8Array(16)), value => value.toString(16).padStart(2, "0")).join("");
}

export function isFreshRecovery(copy: RecoveryCopy): boolean {
  return copy.saved >= Date.now() - maxAge;
}

function request<T>(pending: IDBRequest<T>): Promise<T> {
  return new Promise((resolve, reject) => {
    pending.onsuccess = () => resolve(pending.result);
    pending.onerror = () => reject(pending.error);
  });
}

async function database() {
  const pending = indexedDB.open("pressprout-draft-recovery", 1);
  pending.onupgradeneeded = () => {
    const copies = pending.result.createObjectStore(copyStore, {keyPath: "id"});
    copies.createIndex(scopeIndex, ["account", "scope"]);
    pending.result.createObjectStore(catalogStore, {keyPath: "id"});
    pending.result.createObjectStore(epochStore);
  };
  return request(pending);
}

async function transact<T>(run: (copies: IDBObjectStore, epochs: IDBObjectStore, catalog: IDBObjectStore) => Promise<T>) {
  const db = await database();
  try {
    const tx = db.transaction([copyStore, epochStore, catalogStore], "readwrite");
    const finished = new Promise<void>((resolve, reject) => {
      tx.oncomplete = () => resolve();
      tx.onabort = () => reject(tx.error);
    });
    const [result] = await Promise.all([run(tx.objectStore(copyStore), tx.objectStore(epochStore), tx.objectStore(catalogStore)), finished]);
    return result;
  } finally { db.close(); }
}

function remove(copies: IDBObjectStore, catalog: IDBObjectStore, id: string) {
  copies.delete(id);
  catalog.delete(id);
}

export function loadRecoveryCopies(account: string, scope: string) {
  return transact(async (copies, epochs, catalog) => {
    const [entries, epoch, summaries] = await Promise.all([
      request<RecoveryCopy[]>(copies.index(scopeIndex).getAll([account, scope])),
      request<string | undefined>(epochs.get(account)),
      request<CopySummary[]>(catalog.getAll()),
    ]);
    const cutoff = Date.now() - maxAge;
    for (const entry of summaries) if (entry.saved < cutoff) remove(copies, catalog, entry.id);
    return {epoch, copies: entries.filter(entry => entry.saved >= cutoff)
      .sort((first, second) => second.saved - first.saved)};
  });
}

export function writeRecoveryCopy(input: Omit<RecoveryCopy, "bytes">, epoch: string | undefined) {
  // A UTF-16 upper bound avoids another copy of a potentially large draft.
  const bytes = JSON.stringify(input).length * 2;
  if (bytes > maxCopyBytes) return Promise.resolve(false);
  return transact(async (copies, epochs, catalog) => {
    const latest = await request<string | undefined>(epochs.get(input.account));
    // Revoke writes still queued in other tabs when this account signs out.
    if (latest !== epoch) return false;
    // Size accounting never hydrates another account's draft payloads.
    const previous = await request<CopySummary[]>(catalog.getAll());
    let used = bytes, count = 1;
    const cutoff = Date.now() - maxAge;
    for (const entry of previous.sort((first, second) => second.saved - first.saved)) {
      if (entry.id === input.id) continue;
      if (entry.saved < cutoff || count >= maxCopies || used + entry.bytes > maxBytes) remove(copies, catalog, entry.id);
      else { used += entry.bytes; count++; }
    }
    copies.put({...input, bytes});
    const {id, account, scope, saved} = input;
    catalog.put({id, account, scope, saved, bytes} satisfies CopySummary);
    return true;
  });
}

export function removeRecoveryCopies(account: string, targets: {id: string; saved?: number}[]) {
  return transact(async (copies, _epochs, catalog) => {
    for (const {id, saved} of targets) {
      const entry = await request<CopySummary | undefined>(catalog.get(id));
      if (entry?.account === account && (saved === undefined || entry.saved === saved)) remove(copies, catalog, id);
    }
  });
}

export async function clearAccountRecovery(session: Session) {
  const account = recoveryAccount(session);
  if (!account) return;
  await transact(async (copies, epochs, catalog) => {
    epochs.put(newRecoveryID(), account);
    for (const entry of await request<CopySummary[]>(catalog.getAll())) {
      if (entry.account === account) remove(copies, catalog, entry.id);
    }
  });
}
