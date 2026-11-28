// Add new type: register a label, namespace and key. The new type opens in the field group
// builder, the next step after registering, as ACF opens a new field group.
import {ScreenHeader} from "@rcooler/react-admin";
import {useEffect} from "react";
import {useMessages} from "../../desk-language";
import {deskHref, navigate} from "../../desk/router";
import {TypeRegistration} from "../../type-tools";
import {groupPath} from "./types-api";
import {typesMessages} from "./types-messages";

export function TypeNewScreen({reloadTypes, onDirty}: {reloadTypes: () => void; onDirty: (dirty: boolean) => void}) {
  const t = useMessages(typesMessages);
  useEffect(() => () => onDirty(false), [onDirty]);
  return <main className="ps-main ps-types" id="main">
    <ScreenHeader title={t("Add new type")}>
      <p className="ps-muted">{t("The namespace and key name the type's public archive and cannot change later.")}</p>
    </ScreenHeader>
    <TypeRegistration disabled={false} onCreated={schema => {
      reloadTypes();
      navigate(deskHref(groupPath({location: "type", key: schema.definition.type_id}), {created: 1}), {force: true});
    }}/>
  </main>;
}
