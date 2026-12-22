import {can, readsDrafts} from "../../api";
import type {Session} from "../../api";
import {deskMessage, defineDeskFeature} from "../../desk/registry";
import {workspaceMessages} from "../../workspace-messages";
import {readsStatistics} from "./overview-api";
import {OverviewScreen} from "./overview-screen";

// The areas the overview sums up: a reader of none of them has no overview.
const hasOverview = (session: Session) => readsDrafts(session) || can(session, "media") || can(session, "users") ||
  can(session, "settings") || readsStatistics(session);

// Overview (dashboard). Owner session: Dashboard refresh.
export const overviewFeature = defineDeskFeature({
  key: "overview",
  screens: [{
    id: "overview", path: "overview", title: deskMessage(workspaceMessages, "Overview"), visible: hasOverview, keepsArticle: true,
    render: ({session, types, articles, setDirty, setBusy}) => <OverviewScreen session={session} types={types}
      canCreate={!!articles.create} onDirty={setDirty} onBusy={setBusy}/>,
  }],
  menu: [{section: "overview", screen: "overview", order: 0}],
});
