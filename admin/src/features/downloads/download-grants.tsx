import {useEffect, useState} from "react";
import {Notice} from "@rcooler/react-admin";
import {errorText} from "../../api";
import {useDeskLanguage, useMessages} from "../../desk-language";
import {formatCount, formatDownloadDate, grantState, isZero, shortID} from "./download-format";
import type {GrantState} from "./download-format";
import {DownloadIssue} from "./download-issue";
import {listGrants, revokeGrant} from "./downloads-api";
import type {DownloadDetail, DownloadGrant, GrantPage} from "./downloads-api";
import {downloadsMessages} from "./downloads-messages";
import {Badge} from "./ui/badge";

const pageSize = 20;

// The grants a download issued, newest first: version, expiry, transfers against the per-grant
// limit, accepted terms and whether an account is bound (never which). A grant can be issued here
// when the server holds a grant key (its token is shown once) or on the command line, and revoked here.
export function DownloadGrants({canSearch, detail, deny, onDirty, onChanged}: {
  canSearch: boolean; detail: DownloadDetail; deny: (error: unknown) => boolean; onDirty: (dirty: boolean) => void; onChanged: () => void;
}) {
  const id = detail.package_id;
  const t = useMessages(downloadsMessages);
  const {locale} = useDeskLanguage();
  const [cursors, setCursors] = useState<string[]>([""]);
  const [page, setPage] = useState<GrantPage>();
  const [problem, setProblem] = useState("");
  const [revoking, setRevoking] = useState("");
  const [notice, setNotice] = useState("");
  const [revision, setRevision] = useState(0);
  const before = cursors[cursors.length - 1];

  useEffect(() => {
    const request = new AbortController();
    setProblem("");
    listGrants(id, before, pageSize, AbortSignal.any([request.signal, AbortSignal.timeout(15_000)])).then(found => {
      if (!request.signal.aborted) setPage(found);
    }, error => {
      if (!request.signal.aborted && !deny(error)) setProblem(errorText(error));
    });
    return () => request.abort();
  }, [id, before, revision, detail.revision, deny]);

  const revoke = async (grant: DownloadGrant) => {
    if (revoking || !window.confirm(t("Revoke grant {grant}? Its holder can no longer download. This cannot be undone.", {grant: shortID(grant.grant_id)}))) return;
    setRevoking(grant.grant_id);
    setNotice("");
    try {
      await revokeGrant(grant.grant_id);
      setNotice(t("Grant {grant} revoked.", {grant: shortID(grant.grant_id)}));
      setRevision(previous => previous + 1);
      onChanged();
    } catch (error) {
      if (!deny(error)) setProblem(errorText(error));
    } finally {
      setRevoking("");
    }
  };
  const stateBadge = (state: GrantState) => state === "active" ? <Badge>{t("Active")}</Badge>
    : state === "used" ? <Badge tone="off">{t("Used up")}</Badge>
      : state === "expired" ? <Badge tone="off">{t("Expired")}</Badge> : <Badge tone="warn">{t("Revoked")}</Badge>;

  return <div className="ps-dl-box">
    {notice && <Notice tone="success" inline><p>{notice}</p></Notice>}
    {problem && <Notice tone="error" inline>
      <p>{t("Could not load the grants.")} <span lang="en">{problem}</span></p>
      <button type="button" className="rc-button" onClick={() => setRevision(previous => previous + 1)}>{t("Retry")}</button>
    </Notice>}
    {!page && !problem && <p role="status">{t("Loading grants…")}</p>}
    {page && !page.items.length && <p>{t("No grants yet.")}</p>}
    {page && !!page.items.length && <div className="ps-dl-scroll" role="region" aria-label={t("Issued grants")} tabIndex={0}>
      <table className="ps-dl-grid">
        <thead><tr>
          <th scope="col">{t("Grant")}</th>
          <th scope="col">{t("Version")}</th>
          <th scope="col">{t("Expires")}</th>
          <th scope="col" className="ps-dl-number">{t("Downloads used")}</th>
          <th scope="col">{t("Terms")}</th>
          <th scope="col">{t("Account")}</th>
          <th scope="col">{t("State")}</th>
          <th scope="col"><span className="visually-hidden">{t("Actions")}</span></th>
        </tr></thead>
        <tbody>{page.items.map(grant => {
          const state = grantState(grant);
          return <tr key={grant.grant_id}>
            <th scope="row"><code title={grant.grant_id}>{shortID(grant.grant_id)}…</code>
              {grant.issued_at && <div className="ps-dl-meta">{t("Issued {date}", {date: formatDownloadDate(grant.issued_at, locale)})}</div>}</th>
            <td><bdi>{grant.file_name}</bdi></td>
            <td><time dateTime={grant.expires_at}>{formatDownloadDate(grant.expires_at, locale)}</time></td>
            <td className="ps-dl-number">{isZero(grant.download_limit) ? formatCount(grant.downloads_used, locale)
              : t("{used} of {limit}", {used: formatCount(grant.downloads_used, locale), limit: formatCount(grant.download_limit, locale)})}</td>
            <td>{isZero(grant.terms_accepted) ? <span className="ps-muted">—</span> : t("Version {version}", {version: formatCount(grant.terms_accepted, locale)})}</td>
            <td>{grant.account_bound ? t("Bound") : <span className="ps-muted">—</span>}</td>
            <td>{stateBadge(state)}</td>
            <td>{state !== "revoked" && state !== "expired" && <button type="button" className="ps-dl-danger-link" disabled={!!revoking}
              aria-label={t("Revoke grant {grant}", {grant: shortID(grant.grant_id)})} onClick={() => void revoke(grant)}>{t("Revoke")}</button>}</td>
          </tr>;
        })}</tbody>
      </table>
    </div>}
    {page && (page.can_issue
      ? <DownloadIssue canSearch={canSearch} detail={detail} deny={deny} onDirty={onDirty} onDone={() => { setRevision(previous => previous + 1); setCursors([""]); onChanged(); }}/>
      : <p className="ps-dl-help">{t("Grants can be issued from the desk once the server starts with PRESSPROUT_DOWNLOAD_GRANT_KEY_FILE.")}</p>)}
    <div className="ps-dl-box-actions">
      {cursors.length > 1 && <button type="button" className="rc-button" onClick={() => setCursors([""])}>{t("Newest grants")}</button>}
      {page?.next && <button type="button" className="rc-button" onClick={() => setCursors(previous => [...previous, page.next as string])}>{t("Older grants")}</button>}
    </div>
    <p className="ps-dl-help">{t("Grants can also be issued with pressprout download grant. A token is shown once when it is issued and is never stored.")}</p>
  </div>;
}
