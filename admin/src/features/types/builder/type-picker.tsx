// "Browse fields": the field types as a searchable grid of cards, grouped like ACF's picker. The
// choice is confirmed with "Select field", so browsing never changes the field.
import {useEffect, useState} from "react";
import {CardPicker, Dialog} from "@rcooler/react-admin";
import {useMessages} from "../../../desk-language";
import {typesMessages} from "../types-messages";
import type {TypesMessage} from "../types-messages";
import {FieldTypeIcon} from "./field-icons";
import {availableFieldTypes, fieldTypeCategories} from "./field-types";
import type {FieldTypeID} from "./field-types";

export function TypePicker({open, value, insideFlexible, references, onPick, onClose}: {
  open: boolean; value: FieldTypeID; insideFlexible: boolean; references: boolean;
  onPick: (type: FieldTypeID) => void; onClose: () => void;
}) {
  const t = useMessages(typesMessages);
  const [selected, setSelected] = useState(value);
  useEffect(() => { if (open) setSelected(value); }, [open, value]);
  const types = availableFieldTypes({insideFlexible, references});
  const options = types.map(type => ({
    value: type.id, label: t(type.label as TypesMessage), group: type.category,
    description: t(type.description as TypesMessage), preview: <FieldTypeIcon type={type.id} size={28}/>,
    badge: type.added ? <span className="ps-fg-new">{t("New")}</span> : undefined,
  }));
  const groups = fieldTypeCategories.filter(category => types.some(type => type.category === category))
    .map(category => ({key: category, label: t(category)}));
  return <Dialog open={open} size="large" title={t("Select field type")} onClose={onClose} closeLabel={t("Close")}
    footer={<>
      <button type="button" className="rc-button" onClick={onClose}>{t("Cancel")}</button>
      <button type="button" className="ps-primary btn btn-primary" onClick={() => { onPick(selected); onClose(); }}>{t("Select field")}</button>
    </>}>
    <CardPicker label={t("Field types")} options={options} value={selected} onSelect={setSelected} groups={groups}
      allLabel={t("All")} groupsLabel={t("Field type groups")} searchLabel={t("Search field types")} autoFocus
      empty={<p className="ps-muted">{t("No field type matches.")}</p>}/>
  </Dialog>;
}
