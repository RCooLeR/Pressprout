import {TaxonomyManagement} from "../../taxonomy-management";
import {deskMessage, defineDeskFeature} from "../../desk/registry";
import {workspaceMessages} from "../../workspace-messages";

// Categories and tags. Owner session: Taxonomies.
export const taxonomiesFeature = defineDeskFeature({
  key: "taxonomies",
  screens: [{
    id: "taxonomy", path: "taxonomies", title: deskMessage(workspaceMessages, "Categories and tags"), visible: session => session.can_operate,
    untranslated: true,
    render: ({session, setDirty, setBusy}) => <TaxonomyManagement publicOrigin={session.public_origin} onDirty={setDirty} onBusy={setBusy}/>,
  }],
  menu: [{section: "articles", screen: "taxonomy", order: 30}],
});
