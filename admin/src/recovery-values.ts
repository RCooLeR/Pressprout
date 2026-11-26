import {parseJSON, writeJSON} from "./api";
import type {RecoveryConflict} from "./recovery-conflicts";

type Occurrence = {
  value: Record<string, unknown>;
  identity: string;
  ordinal: string;
  payload: string;
};

const uuid = /^[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12}$/i;
const nilUUID = "00000000-0000-0000-0000-000000000000";
function id(value: unknown) {
  return typeof value === "string" && uuid.test(value) && value !== nilUUID ? value.toLowerCase() : undefined;
}

function readOccurrences(raw: string) {
  const doc = parseJSON(raw);
  if (!Array.isArray(doc) || doc.length > 10000) return;
  const rows = new Set<string>(), positions = new Set<string>();
  const siblingFields = new Map<string, string>();
  const parents = new Map<string, string>();
  const byID = new Map<string, Occurrence>();
  for (const value of doc) {
    if (value === null || typeof value !== "object" || Array.isArray(value)) return;
    const {value_id, field_id, parent_value_id, row_id, ordinal: order, kind, state, layout} = value;
    const key = id(value_id), field = id(field_id), parent = id(parent_value_id), row = id(row_id);
    if (!key || !field || byID.has(key) || (parent_value_id != null && !parent) || (row_id != null && !row)) return;
    if (typeof kind !== "string" || !["null", "scalar", "container"].includes(state)) return;
    const container = state === "container";
    if (container ? kind !== "container" || !row || typeof layout !== "string" || rows.has(row) : row || layout != null || (kind === "container" && state !== "null")) return;
    if (row) rows.add(row);
    const ordinal = writeJSON(order ?? 0), position = `${parent ?? ""}/${ordinal}`;
    if (!/^(0|[1-9]\d{0,18})$/.test(ordinal) || BigInt(ordinal) > 9223372036854775807n || positions.has(position)) return;
    positions.add(position);
    const sibling = `${parent ?? ""}/${field}`;
    const repeatKind = state !== "null" && (kind === "container" || kind === "reference") ? kind : "";
    const priorKind = siblingFields.get(sibling);
    if (priorKind !== undefined && (!repeatKind || repeatKind !== priorKind)) return;
    siblingFields.set(sibling, repeatKind);
    if (parent) parents.set(key, parent);
    const identity = writeJSON([field, parent ?? null, row ?? null, kind, layout ?? null]);
    const payload = writeJSON(Object.fromEntries(Object.keys(value).filter(name => name !== "ordinal").sort().map(name => [name, value[name]])));
    byID.set(key, {value, identity, ordinal, payload});
  }
  for (const key of parents.keys()) {
    let depth = 0;
    for (let parent = parents.get(key); parent; parent = parents.get(parent)) {
      if (++depth > 32 || byID.get(parent)?.value.state !== "container") return;
    }
  }
  // The array is a serialized tree. Sibling ordinals, rather than input array
  // order, control placement. Sort identities only for comparing structures.
  const shape = writeJSON([...byID.keys()].sort().map(key => [key, byID.get(key)!.identity, byID.get(key)!.ordinal]));
  return {byID, shape};
}

// Keep one coherent tree when row order or membership changes. Merge payloads
// by stable occurrence ID within that tree and keep each value's opaque JSON
// and exact numbers intact. Two different structural edits need whole-field
// review because independently valid trees can have an invalid combination.
export function recoverValues(original: string, saved: string, recovered: string, serverFields?: Set<string>) {
  try {
    const base = readOccurrences(original), server = readOccurrences(saved), local = readOccurrences(recovered);
    if (!base || !server || !local) return;
    if (server.shape !== local.shape && server.shape !== base.shape && local.shape !== base.shape) return;
    const structure = local.shape === base.shape ? server : local;
    for (const [key, previous] of base.byID) {
      const savedValue = server.byID.get(key), localValue = local.byID.get(key);
      // Reusing an ID for a different row, parent, field or kind is ambiguous.
      if ((savedValue && savedValue.identity !== previous.identity) || (localValue && localValue.identity !== previous.identity)) return;
      const survivor = savedValue ?? localValue;
      if (!structure.byID.has(key) && survivor && survivor.payload !== previous.payload) return;
    }
    const merged: Record<string, unknown>[] = [], conflicts: RecoveryConflict[] = [];
    const references = new Set<string>();
    for (const [key, position] of structure.byID) {
      const old = base.byID.get(key), savedValue = server.byID.get(key), localValue = local.byID.get(key);
      let chosen = savedValue ?? localValue ?? position;
      if (savedValue && localValue && savedValue.payload !== localValue.payload) {
        if (!old) return;
        if (savedValue.payload === old.payload) chosen = localValue;
        else if (localValue.payload !== old.payload) {
          // Reference lists enforce uniqueness across sibling targets. Do
          // not offer individual choices whose combination could violate it.
          if (position.value.kind === "reference") return;
          const choice = `value:${key}`;
          conflicts.push({key:choice, label:`Custom field occurrence ${key}`, previous:writeJSON(old.value, true),
            server:writeJSON(savedValue.value, true), local:writeJSON(localValue.value, true)});
          chosen = serverFields?.has(choice) ? savedValue : localValue;
        }
      }
      const {ordinal: _ordinal, ...value} = chosen.value;
      if (Object.hasOwn(position.value, "ordinal")) value.ordinal = position.value.ordinal;
      if (value.kind === "reference" && value.state === "scalar") {
        const reference = writeJSON([id(value.parent_value_id) ?? null, id(value.field_id), id(value.reference_value)]);
        if (references.has(reference)) return;
        references.add(reference);
      }
      merged.push(value);
    }
    return {values: writeJSON(merged, true), conflicts};
  } catch {
    // A partially edited JSON document still belongs in whole-field review.
    return;
  }
}
