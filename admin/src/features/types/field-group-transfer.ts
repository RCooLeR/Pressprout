// Field groups outside content types travel as JSON files that keep field identities, so an
// import onto another site revises the same fields instead of adding new ones.
import {parseJSON, writeJSON} from "../../api";
import type {Field} from "../../api";
import {groupKey, privateLocations, readGroup} from "./types-api";
import type {GroupLocation, GroupRef} from "./types-api";

export interface FieldGroupExport {
  format: "pressprout.field-group"; version: 1; location: Exclude<GroupLocation, "type">; key: string; title: string;
  source_version: number; fields: Field[];
}

/** Downloads a field group outside content types as a JSON file. */
export async function exportGroup(ref: GroupRef) {
  const group = await readGroup(ref);
  if (group.location === "type") return;
  const payload: FieldGroupExport = {format: "pressprout.field-group", version: 1, location: group.location, key: group.key,
    title: group.title, source_version: group.version, fields: group.fields};
  const url = URL.createObjectURL(new Blob([writeJSON(payload, true)], {type: "application/json"}));
  const link = Object.assign(document.createElement("a"), {href: url, download: `pressprout-field-group-${group.location}-${group.key}.json`});
  link.click();
  setTimeout(() => URL.revokeObjectURL(url), 1000);
}

/** The export in a file, or undefined when it is not one. */
export function parseExport(text: string): FieldGroupExport | undefined {
  const parsed = parseJSON(text) as Partial<FieldGroupExport> | null;
  if (parsed?.format !== "pressprout.field-group" || parsed.version !== 1 || !privateLocations.includes(parsed.location as never) ||
    typeof parsed.key !== "string" || !groupKey.test(parsed.key) || typeof parsed.title !== "string" || !Array.isArray(parsed.fields)) return undefined;
  return parsed as FieldGroupExport;
}
