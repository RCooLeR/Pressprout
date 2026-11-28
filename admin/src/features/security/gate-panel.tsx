import {useState} from "react";
import {useMessages} from "../../desk-language";
import type {Session} from "../../api";
import {SecurityScreen} from "./common";
import {securityMessages} from "./security-messages";

const panelTabs = ["overview", "rules", "access", "rate", "brute", "traffic", "events", "history"];

/** The panel address for a tab named in the desk address, the overview otherwise. */
export function gatePanelSource(siteID: string | undefined, tab: string | null): string {
  const params = new URLSearchParams();
  if (siteID) params.set("site", siteID);
  params.set("tab", tab && panelTabs.includes(tab) ? tab : "overview");
  return `/api/v1/security/aegrail-gate?${params}`;
}

// Security › Aegrail Gate: Gate's own server-rendered panel (rules catalog, exceptions, live traffic,
// temporary lockouts, history). Its response CSP forbids scripts; a redundant iframe sandbox would
// block the native meta refresh of live traffic, so the frame is the CSP-protected same-origin page.
export function GatePanel({session, query}: {session: Session; query: URLSearchParams}) {
  const t = useMessages(securityMessages);
  const [revision, setRevision] = useState(0);
  return <SecurityScreen title={t("Aegrail Gate")} className="ps-security-panel"
    lead={t("The firewall's own panel: the rule catalog, exceptions, live traffic with client addresses, temporary lockouts and policy history.")}>
    <div className="ps-security-actions">
      <button type="button" className="rc-button" onClick={() => setRevision(value => value + 1)}>{t("Refresh events")}</button>
    </div>
    <iframe key={revision} className="ps-security-frame" title={t("Aegrail Gate")} src={gatePanelSource(session.site_id, query.get("tab"))}/>
  </SecurityScreen>;
}
