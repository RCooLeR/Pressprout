import {can} from "../../api";
import {deskMessage, defineDeskFeature} from "../../desk/registry";
import {GatePanel} from "./gate-panel";
import {SecurityIPLists} from "./ip-lists";
import {SecurityLogin} from "./login-security";
import {SecurityRateLimits} from "./rate-limits";
import {securityMessages} from "./security-messages";
import {SecurityStatus} from "./status";
import {SecurityTraffic} from "./traffic";

// Security, in the Wordfence layout: Status, Traffic, IP lists, Rate limits and Login security for
// every site-wide operator (Pressprout's own controls work in every build), and the Aegrail Gate
// panel where the server runs Gate. The server checks the operator grant on every request.
export const securityFeature = defineDeskFeature({
  key: "security",
  screens: [
    {id: "security", path: "security", title: deskMessage(securityMessages, "Security"), visible: session => can(session, "users"),
      render: ({session}) => <SecurityStatus session={session}/>},
    {id: "security-traffic", path: "security/traffic", title: deskMessage(securityMessages, "Traffic"), visible: session => can(session, "users"),
      render: ({session, location}) => <SecurityTraffic session={session} query={location.query}/>},
    {id: "security-ip-lists", path: "security/ip-lists", title: deskMessage(securityMessages, "IP lists"), visible: session => can(session, "users"),
      render: ({session, setDirty, setBusy}) => <SecurityIPLists session={session} onDirty={setDirty} onBusy={setBusy}/>},
    {id: "security-rate-limits", path: "security/rate-limits", title: deskMessage(securityMessages, "Rate limits"), visible: session => can(session, "users"),
      render: ({session, setDirty, setBusy}) => <SecurityRateLimits session={session} onDirty={setDirty} onBusy={setBusy}/>},
    {id: "security-login", path: "security/login", title: deskMessage(securityMessages, "Login security"), visible: session => can(session, "users"),
      render: ({session, setBusy}) => <SecurityLogin session={session} onBusy={setBusy}/>},
    {id: "aegrail-gate", path: "security/aegrail-gate", title: deskMessage(securityMessages, "Aegrail Gate"),
      visible: session => can(session, "users") && Boolean(session.aegrail_gate), render: ({session, location, setDirty, setBusy}) =>
        <GatePanel session={session} query={location.query} onDirty={setDirty} onBusy={setBusy}/>},
  ],
  menu: [
    {section: "security", screen: "security", label: deskMessage(securityMessages, "Status"), order: 10},
    {section: "security", screen: "security-traffic", order: 20},
    {section: "security", screen: "security-ip-lists", order: 30},
    {section: "security", screen: "security-rate-limits", order: 40},
    {section: "security", screen: "security-login", order: 50},
    {section: "security", screen: "aegrail-gate", order: 60},
  ],
});
