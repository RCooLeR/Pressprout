import {deskMessage, defineDeskFeature} from "../../desk/registry";
import {remoteMCPMessages} from "./messages";
import {RemoteMCPScreen} from "./screen";

export const remoteMCPFeature = defineDeskFeature({
  key: "remote-mcp",
  screens: [{
    id: "remote-mcp",
    path: "remote-mcp",
    prefix: true,
    title: deskMessage(remoteMCPMessages, "Connected clients"),
    visible: session => !!session.remote_mcp,
    keepsArticle: true,
    render: ({rest}) => <RemoteMCPScreen rest={rest}/>,
  }],
  menu: [{section: "tools", screen: "remote-mcp", order: 30}],
});
