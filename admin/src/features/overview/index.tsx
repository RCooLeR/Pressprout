import {deskMessage, defineDeskFeature} from "../../desk/registry";
import {workspaceMessages} from "../../workspace-messages";
import {OverviewScreen} from "./overview-screen";

// Overview (dashboard). Owner session: Dashboard refresh.
export const overviewFeature = defineDeskFeature({
  key: "overview",
  screens: [{
    id: "overview", path: "overview", title: deskMessage(workspaceMessages, "Overview"), visible: () => true, keepsArticle: true,
    render: ({session, types, articles, setDirty, setBusy}) => <OverviewScreen session={session} types={types}
      canCreate={!!articles.create} onDirty={setDirty} onBusy={setBusy}/>,
  }],
  menu: [{section: "overview", screen: "overview", order: 0}],
});
