import {Overview} from "../../overview";
import type {OverviewDestination} from "../../overview";
import {deskMessage, defineDeskFeature} from "../../desk/registry";
import {workspaceMessages} from "../../workspace-messages";

// Overview (dashboard). Owner session: Dashboard refresh.
export const overviewFeature = defineDeskFeature({
  key: "overview",
  screens: [{
    id: "overview", path: "overview", title: deskMessage(workspaceMessages, "Overview"), visible: () => true, keepsArticle: true,
    render: ({session, types, articles, openScreen}) => <Overview session={session} types={types} canCreate={!!articles.create}
      onOpenArticle={id => articles.open(id)} onNewArticle={() => articles.create?.()}
      onNavigate={(destination: OverviewDestination) => openScreen(destination)}/>,
  }],
  menu: [{section: "overview", screen: "overview", order: 0}],
});
