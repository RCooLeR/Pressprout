import {useState} from "react";
import {useMessages} from "./desk-language";
import {workspaceMessages} from "./workspace-messages";

// The shared response CSP forbids scripts. A redundant iframe sandbox blocks
// native meta refresh, so live traffic uses the CSP-protected same-origin page.
export function AegrailGate() {
  const t = useMessages(workspaceMessages);
  const [revision, setRevision] = useState(0);
  return <main className="ps-main" id="main">
    <h1>{t("Aegrail Gate")}</h1>
    <button type="button" onClick={() => setRevision(value => value + 1)}>{t("Refresh events")}</button>
    <iframe key={revision} className="ps-security-frame" title={t("Aegrail Gate")}
      src="/api/v1/security/aegrail-gate"/>
  </main>;
}
