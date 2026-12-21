import {useEffect, useMemo, useState} from "react";
import type {DragEvent} from "react";
import {APIError} from "../../api";
import {useMessages} from "../../desk-language";
import {blockEditorMessages} from "../editor/blocks/block-editor-messages";
import {BlockIcon} from "../editor/blocks/block-icons";
import {mailPatterns, saveMailPatterns} from "./mail-api";
import type {MailPattern} from "./mail-api";
import {readPattern, writePattern} from "./mail-design";
import type {Pattern} from "./mail-design";
import {mailMessages} from "./mail-messages";
import {ConfirmButton} from "./ui/parts";

export function MailPatterns({current, canInsert, insert, startDrag, endDrag}: {
  current?: Pattern; canInsert: (item: Pattern) => boolean; insert: (item: Pattern) => void;
  startDrag: (event: DragEvent, item: Pattern) => void; endDrag: () => void;
}) {
  const t = useMessages(mailMessages);
  const b = useMessages(blockEditorMessages);
  const [library, setLibrary] = useState<Awaited<ReturnType<typeof mailPatterns>>>();
  const [reload, setReload] = useState(0);
  const [error, setError] = useState("");
  const [saving, setSaving] = useState(false);
  const [editing, setEditing] = useState<MailPattern>();
  const [name, setName] = useState("");
  const [options, setOptions] = useState("");
  useEffect(() => {
    const controller = new AbortController();
    mailPatterns(controller.signal).then(value => {
      if (!controller.signal.aborted) setLibrary(value);
    }, () => {
      if (!controller.signal.aborted) setError(b("Could not load your patterns."));
    });
    return () => controller.abort();
  }, [reload]);

  const items = library?.preferences ?? [];
  const patterns = useMemo(() => library?.preferences.map(item => readPattern(item.source)), [library]);
  const save = async (next: MailPattern[]) => {
    if (!library || saving) return;
    setSaving(true);
    setError("");
    try {
      setLibrary(await saveMailPatterns(next, library.version));
      setOptions("");
      setEditing(undefined);
    } catch (err) {
      setError(err instanceof APIError && err.status === 412 ? t("Your patterns changed elsewhere. Refresh and try again.") :
        t("Could not save. Check the pattern and the library size."));
    } finally {
      setSaving(false);
    }
  };
  const edit = (pattern: MailPattern) => {
    setName(pattern.name);
    setEditing(pattern);
    setOptions("");
  };
  const match = items.find(item => item.name.toLowerCase() === name.trim().toLowerCase());
  const submit = () => {
    if (!editing || !name.trim()) return;
    const next = {name: name.trim(), source: editing.source};
    const original = editing.name || match?.name;
    void save(original ? items.map(item => item.name === original ? next : item) : [...items, next]);
  };
  return <div className="ps-mail-patterns">
    <div className="ps-mail-design-head">
      <strong>{b("My patterns")}</strong>
      <button type="button" aria-label={b("Refresh patterns")} title={b("Refresh patterns")} disabled={saving}
        onClick={() => { setLibrary(undefined); setError(""); setOptions(""); setEditing(item => item && {...item, name: ""}); setReload(reload + 1); }}>
        <BlockIcon name="replace" size={16}/>
      </button>
    </div>
    <p className="ps-mail-note">{t("Patterns belong to your account on this site.")}</p>
    {error && <p role="alert" className="ps-mail-problems">{error}</p>}
    {!library && !error && <span role="status">{b("Loading your patterns…")}</span>}
    {editing ? <div className="ps-mail-pattern-edit">
      <label>{b("Pattern name")}
        <input className="form-control" autoFocus value={name} maxLength={80} disabled={saving}
          onChange={event => setName(event.target.value)}
          onKeyDown={event => {
            if (event.key === "Enter") {
              event.preventDefault();
              if (!match) submit();
            }
          }}/>
      </label>
      {match && !editing.name ? <ConfirmButton key={match.name} label={b("Replace")} question={t("Replace “{title}”?", {title: match.name})}
        confirmLabel={b("Replace")} cancelLabel={t("Cancel")} disabled={!library || saving} onConfirm={submit}/> :
        <button type="button" disabled={!library || saving || !name.trim() || !!match || !editing.name && items.length >= 64} onClick={submit}>{b("Save")}</button>}
      <button type="button" disabled={saving} onClick={() => setEditing(undefined)}>{t("Cancel")}</button>
    </div> : current && <button type="button" className="ps-mail-save-pattern" disabled={!library || saving}
      onClick={() => edit({name: "", source: writePattern(current)})}>
      <BlockIcon name="plus" size={16}/>{"tag" in current ? t("Save block") : t("Save section")}
    </button>}
    {items.map((item, index) => {
      const pattern = patterns?.[index];
      const available = !!pattern && canInsert(pattern);
      const expanded = options === item.name;
      return <div key={item.name} className="ps-mail-pattern">
        <button type="button" title={t("Insert a copy")} disabled={!available} draggable={available}
          onDragStart={event => pattern && startDrag(event, pattern)} onDragEnd={endDrag}
          onClick={() => pattern && insert(pattern)}>
          <BlockIcon name={pattern && "columns" in pattern ? "section" : "pattern"} size={16}/>{item.name}
        </button>
        <button type="button" aria-label={b("Pattern options: {title}", {title: item.name})} aria-expanded={expanded}
          disabled={saving || !!editing} onClick={() => setOptions(expanded ? "" : item.name)}><BlockIcon name="more" size={16}/></button>
        {expanded && <div>
          <button type="button" onClick={() => edit(item)} disabled={saving}>{b("Rename")}</button>
          <ConfirmButton label={b("Delete")} question={t("Delete “{title}”? Existing emails keep their copies.", {title: item.name})}
            confirmLabel={b("Delete")} cancelLabel={t("Cancel")} disabled={saving}
            onConfirm={() => void save(items.filter(entry => entry !== item))}/>
        </div>}
      </div>;
    })}
  </div>;
}
