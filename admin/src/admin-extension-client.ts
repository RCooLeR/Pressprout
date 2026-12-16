import { parseJSON, writeJSON } from "./api";
import type {
  AggregateRecord,
  CommandReceipt,
  CommandRequest,
  ExtensionDefinition,
  ViewClient,
  ViewDefinition,
} from "./sdk-public";
import {
  canonicalUUID,
  exactVersion,
  ExtensionProblem,
  moduleName,
  operationAllowed,
  packageEqual,
  packageHeader,
  validPackage,
} from "./admin-extension-state";
import type { ActiveModule } from "./admin-extension-state";
import type { UIState } from "./admin-extension-state";

const maxResponse = 1 << 20, maxRequest = (64 << 10) + 4096, deadline = 15000;
export async function boundedRequest(
  path: string,
  method = "GET",
  body?: unknown,
  signal?: AbortSignal,
  headers?: Record<string, string>,
) {
  const controller = new AbortController();
  let expired = false;
  const abort = () => controller.abort();
  if (signal?.aborted) controller.abort();
  else signal?.addEventListener("abort", abort, { once: true });
  const timer = setTimeout(() => {
    expired = true;
    controller.abort();
  }, deadline);
  try {
    const text = body === undefined ? undefined : writeJSON(body);
    if (text !== undefined && new TextEncoder().encode(text).length > maxRequest) throw new ExtensionProblem("invalid");
    const response = await fetch(`/api/v1${path}`, {
      method,
      headers: {
        Accept: "application/json",
        ...(text === undefined ? {} : { "Content-Type": "application/json" }),
        ...headers,
      },
      credentials: "same-origin",
      mode: "same-origin",
      redirect: "error",
      cache: "no-store",
      body: text,
      signal: controller.signal,
    });
    const reader = response.body?.getReader();
    const chunks: Uint8Array[] = [];
    let size = 0;
    if (reader) {
      try {
        for (;;) {
          const { value, done } = await reader.read();
          if (done) break;
          size += value.length;
          if (size > maxResponse) {
            await reader.cancel();
            throw new ExtensionProblem("invalid");
          }
          chunks.push(value);
        }
      } finally {
        reader.releaseLock();
      }
    }
    const bytes = new Uint8Array(size);
    let offset = 0;
    for (const chunk of chunks) {
      bytes.set(chunk, offset);
      offset += chunk.length;
    }
    let payload: unknown;
    try {
      payload = size ? parseJSON(new TextDecoder("utf-8", { fatal: true }).decode(bytes)) : null;
    } catch {
      throw new ExtensionProblem("invalid");
    }
    if (!response.ok) {
      throw new ExtensionProblem(
        response.status === 422 && (payload as {type?: unknown} | null)?.type === "urn:pressprout:problem:public-view-too-large"
          ? "public-view-too-large"
          : response.status === 400 || response.status === 422
          ? "rejected"
          : response.status === 401
          ? "unauthorized"
          : response.status === 403
          ? "forbidden"
          : response.status === 409 || response.status === 412
          ? "conflict"
          : response.status === 404 || response.status === 410
          ? "module-changed"
          : "unavailable",
      );
    }
    return payload;
  } catch (error) {
    if (controller.signal.aborted) throw new ExtensionProblem(expired ? "timeout" : "aborted");
    if (error instanceof ExtensionProblem) throw error;
    throw new ExtensionProblem("unavailable");
  } finally {
    clearTimeout(timer);
    signal?.removeEventListener("abort", abort);
  }
}

export async function loadUIState(signal?: AbortSignal): Promise<UIState> {
  const raw = await boundedRequest("/modules/admin", "GET", undefined, signal) as {
    site_id?: unknown;
    user_id?: unknown;
    modules?: unknown;
  };
  if (
    !raw || typeof raw.site_id !== "string" || typeof raw.user_id !== "string" || !canonicalUUID.test(raw.site_id) ||
    !canonicalUUID.test(raw.user_id) || !Array.isArray(raw.modules) || raw.modules.length > 128
  ) throw new ExtensionProblem("invalid");
  const modules: ActiveModule[] = [], owners = new Set<string>();
  for (const value of raw.modules) {
    if (!value || typeof value !== "object") throw new ExtensionProblem("invalid");
    const row = value as ActiveModule, pkg = row.package;
    if (
      !pkg || typeof pkg.ID !== "string" || typeof pkg.Version !== "string" || typeof pkg.Digest !== "string" ||
      !validPackage(pkg) || owners.has(pkg.ID) || typeof row.generation !== "string" ||
      exactVersion(row.generation) === "0" || !Array.isArray(row.aggregates) || row.aggregates.length > 8 ||
      !Array.isArray(row.commands) || row.commands.length > 32
    ) throw new ExtensionProblem("invalid");
    const aggregates = new Set<string>(), commands = new Set<string>();
    for (const id of row.aggregates) {
      if (typeof id !== "string" || !moduleName.test(id) || !id.startsWith(pkg.ID + ".") || aggregates.has(id)) {
        throw new ExtensionProblem("invalid");
      }
      aggregates.add(id);
    }
    for (const command of row.commands) {
      if (
        !command || typeof command.id !== "string" || !moduleName.test(command.id) ||
        !command.id.startsWith(pkg.ID + ".") || commands.has(command.id) || !aggregates.has(command.aggregate)
      ) throw new ExtensionProblem("invalid");
      commands.add(command.id);
    }
    owners.add(pkg.ID);
    modules.push(row);
  }
  return { siteId: raw.site_id, actorId: raw.user_id, modules };
}

export function viewClient(
  extension: ExtensionDefinition,
  view: ViewDefinition,
  initial: UIState,
  refresh: (state: UIState) => void,
  failed: (error: ExtensionProblem) => void,
): ViewClient {
  const check = async (id: string, command: boolean, signal?: AbortSignal) => {
    const current = await loadUIState(signal);
    refresh(current);
    if (current.siteId !== initial.siteId || current.actorId !== initial.actorId) {
      throw new ExtensionProblem("unauthorized");
    }
    const prior = initial.modules.find((module) => packageEqual(module.package, extension.owner));
    const active = current.modules.find((module) => packageEqual(module.package, extension.owner));
    if (!active || active.generation !== prior?.generation) throw new ExtensionProblem("module-changed");
    if (!operationAllowed(extension, view, active, id, command)) throw new ExtensionProblem("undeclared-operation");
  };
  let pending = false;
  // One shared deadline covers both catalog refresh and the operation itself.
  // Each invocation owns a fresh controller, so an explicit retry can proceed.
  const call = async <T>(work: (signal: AbortSignal) => Promise<T>, requested?: AbortSignal) => {
    if (pending) throw new ExtensionProblem("busy");
    pending = true;
    const controller = new AbortController();
    let expired = false;
    const abort = () => controller.abort();
    if (requested?.aborted) controller.abort();
    else requested?.addEventListener("abort", abort, { once: true });
    const timer = setTimeout(() => {
      expired = true;
      controller.abort();
    }, deadline);
    try {
      const result = await work(controller.signal);
      if (controller.signal.aborted) throw new ExtensionProblem(expired ? "timeout" : "aborted");
      return result;
    } catch (error) {
      const problem = expired
        ? new ExtensionProblem("timeout")
        : error instanceof ExtensionProblem
        ? error
        : new ExtensionProblem("unavailable");
      failed(problem);
      throw problem;
    } finally {
      clearTimeout(timer);
      requested?.removeEventListener("abort", abort);
      pending = false;
    }
  };
  const prior = initial.modules.find((module) => packageEqual(module.package, extension.owner));
  const headers = {
    "X-Pressprout-Module-Package": packageHeader(extension.owner),
    "X-Pressprout-Module-Context": `${initial.siteId}/${initial.actorId}/${prior?.generation ?? "0"}`,
  };
  return {
    list: (aggregate: string, options: { limit?: number; after?: string } = {}, signal?: AbortSignal) =>
      call(async (scope) => {
        const limit = options.limit ?? 10, after = options.after;
        if (!Number.isInteger(limit) || limit < 1 || limit > 10 ||
          (after !== undefined && (!/^[A-Za-z0-9_-]+$/.test(after) || after.length > 1024))) {
          throw new ExtensionProblem("invalid");
        }
        await check(aggregate, false, scope);
        const query = new URLSearchParams({limit: String(limit)});
        if (after !== undefined) query.set("after", after);
        const value = await boundedRequest(`/modules/aggregates/${encodeURIComponent(aggregate)}?${query}`, "GET", undefined, scope, headers);
        if (!value || typeof value !== "object" || Array.isArray(value)) throw new ExtensionProblem("invalid");
        const page = value as Record<string, unknown>;
        if (Object.keys(page).some((key) => !["items", "next_cursor"].includes(key)) || !Array.isArray(page.items) || page.items.length > limit ||
          (page.next_cursor !== undefined && (typeof page.next_cursor !== "string" || !/^[A-Za-z0-9_-]+$/.test(page.next_cursor) || page.next_cursor.length > 1024))) throw new ExtensionProblem("invalid");
        const seen = new Set<string>();
        const items = page.items.map((entry: unknown) => {
          if (!entry || typeof entry !== "object" || Array.isArray(entry)) throw new ExtensionProblem("invalid");
          const row = entry as Record<string, unknown>;
          if (typeof row.record_id !== "string" || !canonicalUUID.test(row.record_id) || seen.has(row.record_id) ||
            !row.public_data || typeof row.public_data !== "object" || Array.isArray(row.public_data) ||
            Object.keys(row).some((key) => !["record_id", "version", "public_data"].includes(key))) throw new ExtensionProblem("invalid");
          seen.add(row.record_id);
          const version = exactVersion(row.version);
          if (version === "0") throw new ExtensionProblem("invalid");
          return {recordId: row.record_id, version, publicData: row.public_data};
        });
        return {items, ...(page.next_cursor === undefined ? {} : {nextCursor: page.next_cursor as string})};
      }, signal),
    read: (aggregate: string, recordId: string, signal?: AbortSignal) =>
      call(async (scope) => {
        if (!canonicalUUID.test(recordId)) throw new ExtensionProblem("invalid");
        await check(aggregate, false, scope);
        const row = await boundedRequest(
          `/modules/aggregates/${encodeURIComponent(aggregate)}/${recordId}`,
          "GET",
          undefined,
          scope,
          headers,
        ) as Record<string, unknown>;
        if (
          !row || row.record_id !== recordId || row.private_data === undefined || row.public_data === undefined
        ) throw new ExtensionProblem("invalid");
        return {
          recordId,
          version: exactVersion(row.version),
          privateData: row.private_data,
          publicData: row.public_data,
        } as AggregateRecord;
      }, signal),
    run: (command: string, request: CommandRequest, signal?: AbortSignal) =>
      call(async (scope) => {
        if (
          view.readOnly || !canonicalUUID.test(request.recordId) || !canonicalUUID.test(request.requestId)
        ) throw new ExtensionProblem("invalid");
        const recordId = request.recordId, requestId = request.requestId;
        const text = writeJSON({
          record_id: recordId,
          request_id: requestId,
          expected_version: parseJSON(exactVersion(request.expectedVersion)),
          payload: request.payload,
        });
        if (new TextEncoder().encode(text).length > maxRequest) throw new ExtensionProblem("invalid");
        const submission = parseJSON(text);
        await check(command, true, scope);
        const row = await boundedRequest(
          `/modules/management/${encodeURIComponent(command)}`,
          "POST",
          submission,
          scope,
          headers,
        ) as Record<string, unknown>;
        if (
          !row || row.request_id !== requestId || row.record_id !== recordId ||
          row.command !== command || !packageEqual(row.package as CommandReceipt["package"], extension.owner) ||
          typeof row.purged !== "boolean"
        ) throw new ExtensionProblem("invalid");
        return {
          requestId,
          recordId,
          version: exactVersion(row.version),
          purged: row.purged,
          command,
          package: extension.owner,
        } as CommandReceipt;
      }, signal),
  };
}
