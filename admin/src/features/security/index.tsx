import {AegrailGate} from "../../aegrail-gate";
import {deskMessage, defineDeskFeature} from "../../desk/registry";
import {workspaceMessages} from "../../workspace-messages";

// The optional Aegrail Gate firewall. Owner session: Security and firewall.
export const securityFeature = defineDeskFeature({
  key: "security",
  screens: [{
    id: "aegrail-gate", path: "security/aegrail-gate", title: deskMessage(workspaceMessages, "Aegrail Gate"),
    visible: session => session.can_operate && Boolean(session.aegrail_gate), render: () => <AegrailGate/>,
  }],
  menu: [{section: "security", screen: "aegrail-gate", order: 10}],
});
