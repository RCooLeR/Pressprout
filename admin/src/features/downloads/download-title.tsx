import {useEffect, useId, useRef, useState} from "react";
import type {FormEvent} from "react";
import {Notice} from "@rcooler/react-admin";
import {errorText} from "../../api";
import {useMessages} from "../../desk-language";
import {maxLabelBytes, utf8Bytes} from "./download-format";
import {renameDownload, staleState} from "./downloads-api";
import type {DownloadDetail} from "./downloads-api";
import {downloadsMessages} from "./downloads-messages";

// The download's title with an Edit title control. The rename is saved at the revision the
// screen showed; a stale one gets the current download back and the screen takes it.
export function DownloadTitle({detail, deny, onSaved, onStale, onDirty, onBusy}: {
  detail: DownloadDetail; deny: (error: unknown) => boolean;
  onSaved: (detail: DownloadDetail) => void; onStale: (detail: DownloadDetail) => void;
  onDirty: (dirty: boolean) => void; onBusy: (busy: boolean) => void;
}) {
  const t = useMessages(downloadsMessages);
  const field = useId();
  const [editing, setEditing] = useState(false);
  const [draft, setDraft] = useState("");
  const [busy, setBusy] = useState(false);
  const [problem, setProblem] = useState("");
  const input = useRef<HTMLInputElement>(null);
  const opener = useRef<HTMLButtonElement>(null);
  const label = draft.trim();
  const invalid = label === "" || utf8Bytes(label) > maxLabelBytes;
  const closed = detail.revoked;
  useEffect(() => { onDirty(editing && draft !== detail.label); }, [editing, draft, detail.label, onDirty]);
  useEffect(() => { onBusy(busy); }, [busy, onBusy]);
  useEffect(() => { if (editing) input.current?.focus(); }, [editing]);

  const close = () => {
    setEditing(false);
    setProblem("");
    requestAnimationFrame(() => opener.current?.focus());
  };
  const open = () => { setDraft(detail.label); setProblem(""); setEditing(true); };
  const submit = async (event: FormEvent) => {
    event.preventDefault();
    if (busy || invalid) return;
    if (label === detail.label) { close(); return; }
    setBusy(true);
    setProblem("");
    try {
      onSaved(await renameDownload(detail.package_id, detail.revision, label));
      setEditing(false);
    } catch (error) {
      const current = staleState<DownloadDetail>(error);
      if (current) { onStale(current); setEditing(false); }
      else if (!deny(error)) setProblem(errorText(error));
    } finally {
      setBusy(false);
    }
  };

  if (!editing) return <div className="ps-dl-title-row">
    <h2><bdi>{detail.label}</bdi></h2>
    <button ref={opener} type="button" className="rc-button" onClick={open}>{t("Edit title")}</button>
  </div>;
  return <form className="ps-dl-title-form" onSubmit={event => void submit(event)} onKeyDown={event => { if (event.key === "Escape" && !busy) close(); }}>
    <h2 className="visually-hidden">{detail.label}</h2>
    <label htmlFor={field}>{t("Title")}</label>
    <input ref={input} id={field} type="text" value={draft} disabled={busy} aria-invalid={invalid} aria-describedby={`${field}-help`}
      onChange={event => setDraft(event.target.value)}/>
    <p id={`${field}-help`} className="ps-dl-help">{invalid && draft !== "" ? t("A title holds at most 255 bytes.") : t("Shown in the desk and the log; readers see the file name.")}</p>
    {problem && <Notice tone="error" inline><p>{t("Could not save the title.")} <span lang="en">{problem}</span></p></Notice>}
    <div className="ps-dl-box-actions">
      <button type="submit" className="rc-button rc-button-primary" disabled={busy || invalid}>{busy ? t("Saving…") : t("Save")}</button>
      <button type="button" className="rc-button" disabled={busy} onClick={close}>{t("Cancel")}</button>
    </div>
  </form>;
}
