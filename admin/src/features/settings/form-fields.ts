import {api, type Field, type TypeSchema} from "../../api";
import {nilID, parentOf} from "../types/builder/schema-model";

export async function loadFormFields(typeID: string): Promise<Field[]> {
  const {definition} = await api<TypeSchema>(`/types/${encodeURIComponent(typeID)}`);
  return (definition.fields ?? []).filter(field =>
    parentOf(field) === nilID &&
    (["text", "integer", "decimal", "date", "boolean"].includes(field.kind) ||
      (field.kind === "json" && field.choice_list && field.choices?.length)) &&
    !field.choices?.some(choice => /[\r\n]/.test(choice.value)));
}
