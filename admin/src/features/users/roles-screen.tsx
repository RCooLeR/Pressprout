import {useEffect, useState} from "react";
import {Notice, ScreenHeader} from "@rcooler/react-admin";
import {errorText} from "../../api";
import type {Session} from "../../api";
import {useDeskLanguage, useMessages} from "../../desk-language";
import {deskPlural} from "../../desk-language-packs";
import {deskHref} from "../../desk/router";
import {accessLost, countUsers, readCapabilities} from "./api";
import type {CapabilityMatrix, RoleCounts} from "./api";
import {NetworkSites} from "./network-sites";
import {CapabilityMark} from "./ui/capability-mark";
import {useCapabilityLabel, useCustomRoles, useRoleLabel} from "./use-roles";
import {userLinks, usersMessages} from "./users-messages";

const scopes = {"site-wide": "Whole site only", locale: "One language required", any: "Any language or article"} as const;

// Roles: what each built-in and custom role may do, read from the server's own policy, with the
// number of accounts holding it. Network operators also see the other sites of the network.
export function RolesScreen({session, close}: {session: Session; close: (message?: string) => void}) {
  const t = useMessages(usersMessages);
  const {locale} = useDeskLanguage();
  const capabilityLabel = useCapabilityLabel();
  const [matrix, setMatrix] = useState<CapabilityMatrix>();
  const [counts, setCounts] = useState<RoleCounts>();
  const [problem, setProblem] = useState("");
  const [attempt, setAttempt] = useState(0);
  const deny = (error: unknown) => {
    if (!accessLost(error)) return false;
    close(t("Your access to manage users changed. Sign in again."));
    return true;
  };
  const custom = useCustomRoles(deny);
  const roleLabel = useRoleLabel(custom.roles);
  useEffect(() => {
    const request = new AbortController();
    setProblem("");
    Promise.all([readCapabilities(request.signal), countUsers(request.signal)]).then(([capabilities, held]) => {
      if (request.signal.aborted) return;
      setMatrix(capabilities);
      setCounts(held);
    }).catch(error => {
      if (!request.signal.aborted && !deny(error)) setProblem(errorText(error));
    });
    return () => request.abort();
  }, [attempt]);

  const columns = matrix ? [
    ...matrix.roles.map(role => ({id: role.id, custom: false, capabilities: role.capabilities, scope: role.scope})),
    ...[...custom.roles].sort((left, right) => left.label.localeCompare(right.label))
      .map(role => ({id: role.id, custom: true, capabilities: role.capabilities, scope: "any" as const})),
  ] : [];
  const count = (role: string) => counts?.roles.find(entry => entry.role === role)?.count ?? 0;
  return <main className="ps-main ps-users ps-users-roles" id="main">
    <ScreenHeader title={t("Roles")}>
      <p className="ps-users-lead">{t("What each role may do on this site. A grant can also narrow a role to one language or one article; the site always keeps one site-wide administrator.")}</p>
      {(problem || custom.problem) && <Notice tone="error">
        <p>{t("Could not load the roles.")} <span lang="en">{problem || custom.problem}</span></p>
        <button type="button" className="rc-button" onClick={() => { setAttempt(previous => previous + 1); custom.retry(); }}>{t("Retry")}</button>
      </Notice>}
    </ScreenHeader>
    {!matrix && !problem && <p role="status">{t("Loading roles…")}</p>}
    {matrix && <div className="ps-users-matrix-box">
      <table className="ps-users-matrix">
        <caption className="visually-hidden">{t("Capabilities by role")}</caption>
        <thead><tr>
          <th scope="col" className="ps-users-matrix-capability">{t("Capability")}</th>
          {columns.map(role => <th key={role.id} scope="col">
            <span className="ps-users-matrix-role">{roleLabel(role.id)}{role.custom && <span className="ps-users-tag">{t("custom")}</span>}</span>
            <a href={deskHref("users", {role: role.id})}>{count(role.id) ? deskPlural(locale, userLinks, count(role.id)) : t("No users")}</a>
          </th>)}
        </tr></thead>
        <tbody>{matrix.capabilities.map(capability => <tr key={capability}>
          <th scope="row">{capabilityLabel(capability)}
            {capability === "site.manage_themes" && <small>{t("Site-wide grants only")}</small>}
            {capability === "site.operate" && <small>{t("Site-wide administrators only")}</small>}
          </th>
          {columns.map(role => <td key={role.id}><CapabilityMark allowed={role.capabilities.includes(capability)} yes={t("Yes")} no={t("No")}/></td>)}
        </tr>)}</tbody>
        <tfoot><tr>
          <th scope="row">{t("Scope")}</th>
          {columns.map(role => <td key={role.id}>{t(scopes[role.scope])}</td>)}
        </tr></tfoot>
      </table>
    </div>}
    {matrix && !custom.roles.length && !custom.pending && <p className="ps-muted">{t("This site has no custom roles. An operator defines them with the pressprout CLI.")}</p>}
    {session.can_manage_network && <NetworkSites session={session}/>}
  </main>;
}
