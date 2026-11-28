// The field group builder for the first of the given content types. The Content types screens
// open groups by address (features/types); this entry keeps embedding the builder simple.
import type {ContentType} from "./api";
import {useMessages} from "./desk-language";
import {FieldGroupEditor} from "./features/types/builder/field-group-editor";
import {schemaMessages} from "./schema-messages";

export function SchemaEditor({types, onSaved, onDirty}: {types: ContentType[]; onSaved: () => void; onDirty: (dirty: boolean) => void}) {
  const t = useMessages(schemaMessages);
  const selected = types[0]?.type_id;
  if (!selected) return <p className="ps-muted">{t("No types are registered.")}</p>;
  return <FieldGroupEditor group={{location: "type", key: selected}} onSaved={() => onSaved()} onDirty={onDirty}/>;
}
