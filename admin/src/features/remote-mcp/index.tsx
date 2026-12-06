import {can} from "../../api";
import {deskMessage, defineDeskFeature} from "../../desk/registry";
import {agentMessages} from "./agent-messages";
import {AgentRequestsScreen, AgentSettingsScreen, AgentsScreen} from "./agents";
import {remoteMCPMessages} from "./messages";
import {RemoteMCPScreen} from "./screen";

// Remote MCP: the consent screen an agent's authorization lands on, the
// agents and shared-article clients the account connected, the approval inbox
// and the site's agent settings. The server checks every action again.
export const remoteMCPFeature = defineDeskFeature({
  key: "remote-mcp",
  module: "agents",
  screens: [{
    id: "remote-mcp",
    path: "remote-mcp",
    prefix: true,
    title: deskMessage(remoteMCPMessages, "Connected clients"),
    visible: session => !!session.remote_mcp,
    keepsArticle: true,
    render: ({rest}) => <RemoteMCPScreen rest={rest}/>,
  }, {
    id: "agents",
    path: "agents",
    title: deskMessage(agentMessages, "Connected agents"),
    visible: session => !!session.remote_mcp && (can(session, "agents") || can(session, "users")),
    keepsArticle: true,
    render: ({session}) => <AgentsScreen session={session}/>,
  }, {
    id: "agent-requests",
    path: "agents/requests",
    title: deskMessage(agentMessages, "Approval inbox"),
    visible: session => !!session.remote_mcp && (can(session, "publish") || can(session, "agents")),
    keepsArticle: true,
    render: () => <AgentRequestsScreen/>,
  }, {
    id: "agent-settings",
    path: "settings/agents",
    title: deskMessage(agentMessages, "Agent settings"),
    visible: session => !!session.remote_mcp && can(session, "settings"),
    render: ({setDirty, setBusy}) => <AgentSettingsScreen onDirty={setDirty} onBusy={setBusy}/>,
  }],
  menu: [
    {section: "tools", screen: "remote-mcp", order: 30},
    {section: "tools", screen: "agents", order: 31},
    {section: "tools", screen: "agent-requests", order: 32},
    {section: "settings", screen: "agent-settings", order: 60},
  ],
});
