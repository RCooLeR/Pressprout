import {useEffect, useId, useRef, useState} from "react";
import type {FormEvent} from "react";
import {Notice} from "@rcooler/react-admin";
import {errorText} from "../../api";
import {useDeskLanguage, useMessages} from "../../desk-language";
import {maxNotesBytes, utf8Bytes} from "./download-format";
import {saveNotes, staleState} from "./downloads-api";
import type {DownloadVersion, NotesState} from "./downloads-api";
import {downloadsMessages} from "./downloads-messages";

export interface NotesFlags {dirty: boolean; busy: boolean}

// One version's notes: shown as written, or edited in a textarea with a byte counter. The save
// carries the notes revision the row showed; a stale one gets the current notes back.
export function VersionNotes({packageID, file, deny, onSaved, onFlags}: {
  packageID: string; file: DownloadVersion; deny: (error: unknown) => boolean;
  onSaved: (state: NotesState) => void; onFlags: (versionID: string, flags?: NotesFlags) => void;
}) {
  const t = useMessages(downloadsMessages);
  const {locale} = useDeskLanguage();
  const field = useId();
  const [editing, setEditing] = useState(false);
  const [draft, setDraft] = useState("");
  const [busy, setBusy] = useState(false);
  const [problem, setProblem] = useState("");
  const [warning, setWarning] = useState(false);
  const [saved, setSaved] = useState(false);
  const area = useRef<HTMLTextAreaElement>(null);
  const opener = useRef<HTMLButtonElement>(null);
  const bytes = utf8Bytes(draft);
  const tooLong = bytes > maxNotesBytes;
  const dirty = editing && draft !== file.notes;
  useEffect(() => {
    onFlags(file.version_id, {dirty, busy});
    return () => onFlags(file.version_id);
  }, [dirty, busy, file.version_id, onFlags]);
  useEffect(() => { if (editing) area.current?.focus(); }, [editing]);

  const close = () => {
    setEditing(false);
    setProblem("");
    requestAnimationFrame(() => opener.current?.focus());
  };
  const open = () => { setDraft(file.notes); setProblem(""); setWarning(false); setSaved(false); setEditing(true); };
  const submit = async (event: FormEvent) => {
    event.preventDefault();
    if (busy || tooLong) return;
    if (draft === file.notes) { close(); return; }
    setBusy(true);
    setProblem("");
    try {
      onSaved(await saveNotes(packageID, file.version_id, file.notes_revision, draft));
      setSaved(true);
      setEditing(false);
    } catch (error) {
      const current = staleState<NotesState>(error);
      if (current) { onSaved(current); setWarning(true); setEditing(false); }
      else if (!deny(error)) setProblem(errorText(error));
    } finally {
      setBusy(false);
    }
  };

  return <div className="ps-dl-notes">
    {warning && <Notice tone="warning" inline><p>{t("The notes changed elsewhere. The current notes are shown.")}</p></Notice>}
    {saved && !editing && <p className="ps-dl-help" role="status">{t("Notes saved.")}</p>}
    {!editing && <>
      {file.notes ? <p className="ps-dl-notes-text">{file.notes}</p> : <p className="ps-dl-help">{t("No notes")}</p>}
      <button ref={opener} type="button" className="rc-button" aria-label={t("Edit notes for {name}", {name: file.name})} onClick={open}>{t("Edit notes")}</button>
    </>}
    {editing && <form onSubmit={event => void submit(event)} onKeyDown={event => { if (event.key === "Escape" && !busy) close(); }}>
      <label htmlFor={field}>{t("Notes for {name}", {name: file.name})}</label>
      <textarea ref={area} id={field} rows={5} value={draft} disabled={busy} aria-invalid={tooLong} aria-describedby={`${field}-count`}
        onChange={event => setDraft(event.target.value)}/>
      <p id={`${field}-count`} className={tooLong ? "ps-dl-error" : "ps-dl-help"}>
        {t("{used} of {limit} bytes", {used: bytes.toLocaleString(locale), limit: maxNotesBytes.toLocaleString(locale)})}
        {tooLong && <> · {t("The notes are too long.")}</>}
      </p>
      {problem && <Notice tone="error" inline><p>{t("Could not save the notes.")} <span lang="en">{problem}</span></p></Notice>}
      <div className="ps-dl-box-actions">
        <button type="submit" className="rc-button rc-button-primary" disabled={busy || tooLong}>{busy ? t("Saving…") : t("Save")}</button>
        <button type="button" className="rc-button" disabled={busy} onClick={close}>{t("Cancel")}</button>
      </div>
    </form>}
  </div>;
}
