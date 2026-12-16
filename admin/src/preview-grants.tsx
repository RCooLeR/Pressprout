import {useEffect, useState} from "react";
import {api, errorText} from "./api";
import {articleMessages} from "./article-messages";
import {useMessages} from "./desk-language";
import {previewChanges, revokePreview, usePreviewLinks} from "./use-preview-links";

interface Grant {
  id: string;
  revision: number;
  expires_at: string;
  flexible_row_id?: string;
  theme_id?: string;
  theme_version?: string;
}

export function PreviewGrants({contentID}: {contentID: string}) {
  const t = useMessages(articleMessages);
  const endpoint = `/content/${contentID}/previews`;
  const [open, setOpen] = useState(false);
  const [loading, setLoading] = useState(true);
  const [busy, setBusy] = useState(false);
  const [problem, setProblem] = useState("");
  const [links, setLinks] = usePreviewLinks<Grant>();

  useEffect(() => {
    if (!open) return;
    let controller: AbortController;
    function refresh() {
      controller?.abort();
      controller = new AbortController();
      const {signal} = controller;
      setLoading(true);
      setProblem("");
      api<{items: Grant[]}>(endpoint, "GET", undefined, undefined, signal).then(result => {
        if (!signal.aborted) setLinks(result.items ?? []);
      }, error => {
        if (!signal.aborted) setProblem(errorText(error));
      }).finally(() => { if (!signal.aborted) setLoading(false); });
    }
    refresh();
    previewChanges.addEventListener("created", refresh);
    previewChanges.addEventListener("revoked", refresh);
    return () => {
      controller.abort();
      previewChanges.removeEventListener("created", refresh);
      previewChanges.removeEventListener("revoked", refresh);
    };
  }, [open, endpoint, setLinks]);

  async function revoke(id: string) {
    setBusy(true);
    setProblem("");
    try { await revokePreview(endpoint, id); }
    catch (error) { setProblem(errorText(error)); }
    finally { setBusy(false); }
  }

  return <details onToggle={event => setOpen(event.currentTarget.open)}>
    <summary>{t("Manage preview links")}</summary>
    {open && <>
      {problem && <p role="alert" lang="en">{problem}</p>}
      {loading ? <p role="status">{t("Loading preview links…")}</p> :
        !problem && !links.length && <p role="status">{t("No active preview links for this article in this session.")}</p>}
      {!loading && links.map(link => <div key={link.id} style={{overflowWrap:"anywhere"}}>
        <strong>{t("Revision {revision} · expires {time}", {revision:link.revision, time:new Date(link.expires_at).toLocaleString()})}</strong>
        {link.flexible_row_id && <div>{t("Row {id}", {id:link.flexible_row_id})}</div>}
        {link.theme_id && <div>{link.theme_id} {link.theme_version}</div>}
        <div><code>{link.id}</code></div>
        <button type="button" disabled={busy} onClick={() => void revoke(link.id)}>{t("Revoke preview link")}</button>
      </div>)}
    </>}
  </details>;
}
