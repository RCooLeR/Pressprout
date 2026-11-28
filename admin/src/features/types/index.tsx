import {SchemaEditor} from "../../schema";
import {deskMessage, defineDeskFeature} from "../../desk/registry";
import {workspaceMessages} from "../../workspace-messages";

// Content types and their fields. Owner session: Custom types and fields.
export const typesFeature = defineDeskFeature({
  key: "types",
  screens: [{
    id: "types", path: "types", title: deskMessage(workspaceMessages, "Content types"), visible: session => session.can_operate, untranslated: true,
    render: ({types, reloadTypes, setDirty}) => <main className="ps-main ps-types" id="main">
      <SchemaEditor types={types} onSaved={reloadTypes} onDirty={setDirty}/>
    </main>,
  }],
  menu: [{section: "types", screen: "types", order: 10}],
});
