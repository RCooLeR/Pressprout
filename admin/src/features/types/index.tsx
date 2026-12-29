import {can} from "../../api";
import {deskMessage, defineDeskFeature} from "../../desk/registry";
import {FieldGroupsScreen} from "./field-groups-screen";
import {TypeNewScreen} from "./type-new";
import {TypesScreen} from "./types-screen";
import {TypeToolsScreen} from "./tools-screen";
import {typeMenu} from "./type-menu";
import {typesMessages} from "./types-messages";

// Content types and their fields, in the CPT UI and ACF layout: the type list and settings, the
// field group builder for types, options pages, taxonomy terms and user profiles, and import and
// export. Each type also gets its own admin menu section (typeMenu). Owner session: Custom types
// and fields. Longer addresses come first: a prefix screen claims every path below its own.
const managesTypes = (session: {capabilities?: readonly string[]}) => can(session, "settings");

export const typesFeature = defineDeskFeature({
  key: "types",
  screens: [
    {id: "type-new", path: "types/new", title: deskMessage(typesMessages, "Add new type"), visible: managesTypes,
      render: ({types, reloadTypes, setDirty}) => <TypeNewScreen types={types} reloadTypes={reloadTypes} onDirty={setDirty}/>},
    {id: "types-tools", path: "types/tools", title: deskMessage(typesMessages, "Import and export"), visible: managesTypes,
      render: context => <TypeToolsScreen context={context}/>},
    {id: "field-groups", path: "types/fields", prefix: true, title: deskMessage(typesMessages, "Field groups"), visible: managesTypes,
      render: context => <FieldGroupsScreen context={context}/>},
    {id: "types", path: "types", prefix: true, title: deskMessage(typesMessages, "Content types"), visible: managesTypes,
      render: context => <TypesScreen context={context}/>},
  ],
  menu: [
    {section: "types", screen: "types", label: deskMessage(typesMessages, "All types"), order: 10},
    {section: "types", screen: "type-new", order: 15},
    {section: "types", screen: "field-groups", order: 20},
    {section: "types", screen: "types-tools", order: 30},
  ],
  runtimeMenu: typeMenu,
});
