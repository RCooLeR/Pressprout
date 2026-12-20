import {useEffect, useState} from "react";
import {Notice} from "@rcooler/react-admin";
import {errorText} from "../../api";
import type {Session} from "../../api";
import {useMessages} from "../../desk-language";
import {deskHref} from "../../desk/router";
import {useAdminPatternLabels} from "../../desk/admin-pattern-labels";
import {listNetworkSites} from "./api";
import type {NetworkSite} from "./api";
import {usersMessages} from "./users-messages";

const safeOrigin = (value: string) => {
  try {
    const url = new URL(value);
    return (url.protocol === "https:" || url.protocol === "http:") && !url.username && !url.password ? url.origin : "";
  } catch { return ""; }
};

// Per-site access in a network. Accounts and grants are site-local (each site keeps its own
// database), so a site's users are managed on that site's own desk; this list links there.
export function NetworkSites({session}: {session: Session}) {
  const t = useMessages(usersMessages);
  const labels = useAdminPatternLabels();
  const [cursors, setCursors] = useState([""]);
  const [next, setNext] = useState("");
  const [sites, setSites] = useState<NetworkSite[]>();
  const [problem, setProblem] = useState("");
  const [attempt, setAttempt] = useState(0);
  useEffect(() => {
    const request = new AbortController();
    setProblem("");
    setSites(undefined);
    setNext("");
    const after = cursors[cursors.length - 1];
    listNetworkSites(after, request.signal).then(page => {
      if (request.signal.aborted) return;
      if (page.next && page.next <= after) throw new Error("Invalid site cursor.");
      setSites(page.items);
      setNext(page.next ?? "");
    }).catch(error => { if (!request.signal.aborted) setProblem(errorText(error)); });
    return () => request.abort();
  }, [attempt, cursors]);
  return <section className="ps-users-network" aria-labelledby="ps-users-network-heading">
    <h2 id="ps-users-network-heading">{t("Network sites")}</h2>
    <p className="ps-users-lead">{t("Each site in this network keeps its own accounts and grants. Manage a site's users on its own desk.")}</p>
    {problem && <Notice tone="error" inline><p>{t("Could not load the network sites.")} <span lang="en">{problem}</span></p>
      <button type="button" className="rc-button" onClick={() => setAttempt(previous => previous + 1)}>{t("Retry")}</button></Notice>}
    {!sites && !problem && <p role="status">{t("Loading network sites…")}</p>}
    {sites && !sites.length && cursors.length === 1 && <p>{t("The network directory lists no sites yet.")}</p>}
    {!!sites?.length && <div className="ps-users-matrix-box"><table className="ps-users-sites">
      <thead><tr><th scope="col">{t("Site")}</th><th scope="col">{t("Public address")}</th><th scope="col"><span className="visually-hidden">{t("Actions")}</span></th></tr></thead>
      <tbody>{sites.map(site => {
        const here = site.site_id === session.site_id;
        const desk = safeOrigin(site.desk_origin);
        const pending = site.provision_state === "pending" || site.provision_state === "installed";
        return <tr key={site.site_id}>
          <td><strong>{site.display_name}</strong>{here && <> {t("(this site)")}</>}</td>
          <td><bdi>{site.public_origin}</bdi></td>
          <td>{here ? <a href={deskHref("users")}>{t("All users")}</a>
            : pending || !desk ? <span className="ps-muted">{t("Not ready yet")}</span>
              : <a href={desk + "/admin/users"} target="_blank" rel="noopener noreferrer">{t("Manage users on {site}", {site: site.display_name})}</a>}</td>
        </tr>;
      })}</tbody>
    </table></div>}
    {(next || cursors.length > 1) && <nav className="ps-actions" aria-label={labels.pagination}>
      <button type="button" className="rc-button" disabled={cursors.length === 1}
        onClick={() => setCursors(cursors.slice(0, -1))}>{labels.paginationLabels.previous}</button>
      <span>{labels.paginationLabels.page(cursors.length)}</span>
      <button type="button" className="rc-button" disabled={!next}
        onClick={() => setCursors([...cursors, next])}>{labels.paginationLabels.next}</button>
    </nav>}
  </section>;
}
