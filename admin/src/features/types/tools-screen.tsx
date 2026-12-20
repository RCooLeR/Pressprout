// Import and export, as ACF's Tools: content type schemas through the reviewed schema transfer,
// and the field groups of options pages, terms and profiles as JSON files that keep field
// identities, so an import onto another site updates the same fields.
import {useState} from "react";
import {Notice, ScreenHeader} from "@rcooler/react-admin";
import {APIError, errorText} from "../../api";
import {useDeskLanguage, useMessages} from "../../desk-language";
import {fileSize} from "../media/media-api";
import {FileDrop} from "../settings/ui/parts";
import type {DeskScreenContext} from "../../desk/registry";
import {deskHref} from "../../desk/router";
import {reusableSectionType} from "../../sections";
import {TypeTools} from "../../type-tools";
import {useFieldGroups, useLocationLabel} from "./field-groups-screen";
import {exportGroup, parseExport} from "./field-group-transfer";
import type {FieldGroupExport} from "./field-group-transfer";
import {groupPath, readGroup, saveGroup} from "./types-api";
import type {GroupRef, LoadedGroup} from "./types-api";
import {typesMessages} from "./types-messages";
import type {TypesMessage} from "./types-messages";


function FieldGroupImport({maxBytes}: {maxBytes?: number}) {
  const t = useMessages(typesMessages);
  const {locale} = useDeskLanguage();
  const [file, setFile] = useState<File>();
  const [source, setSource] = useState<FieldGroupExport>();
  const [target, setTarget] = useState<LoadedGroup>();
  const [problem, setProblem] = useState<TypesMessage | {detail: string}>();
  const [done, setDone] = useState<GroupRef>();
  const [busy, setBusy] = useState(false);
  const read = async (file: File | undefined) => {
    setFile(file);
    setSource(undefined); setTarget(undefined); setProblem(undefined); setDone(undefined);
    if (!file) return;
    if (file.size > (maxBytes ?? (2 << 20) + 4096)) { setProblem("Choose a file no larger than 2 MiB."); return; }
    setBusy(true);
    try {
      const parsed = parseExport(await file.text());
      if (!parsed) { setProblem("Select a Pressprout field group export."); return; }
      setSource(parsed);
      try { setTarget(await readGroup({location: parsed.location, key: parsed.key})); }
      catch (error) {
        if (!(error instanceof APIError && error.status === 404)) throw error;
        setTarget({location: parsed.location, key: parsed.key, title: parsed.title, version: 0, fields: []});
      }
    } catch (error) { setProblem(error instanceof SyntaxError ? "Select a Pressprout field group export." : {detail: errorText(error)}); }
    finally { setBusy(false); }
  };
  const apply = async () => {
    if (!source || !target) return;
    setBusy(true); setProblem(undefined);
    try {
      await saveGroup(target, source.title, source.fields);
      setDone(target); setSource(undefined); setTarget(undefined);
    } catch (error) {
      setProblem(error instanceof APIError && error.status === 409
        ? "Saved values no longer fit this definition. Keep existing fields and choices, or clear those values first." : {detail: errorText(error)});
    } finally { setBusy(false); }
  };
  return <section className="ps-types-panel" aria-labelledby="field-group-import">
    <h2 id="field-group-import">{t("Import a field group")}</h2>
    {problem && <Notice tone="error"><p>{typeof problem === "string" ? t(problem) : <span lang="en">{problem.detail}</span>}</p></Notice>}
    {done && <Notice tone="success"><p>{t("Field group imported.")} <a href={deskHref(groupPath(done))}>{t("Edit field group")}</a></p></Notice>}
    <FileDrop label={t("Field group export file")} accept="application/json,.json" file={file} disabled={busy} onFile={chosen => void read(chosen)}
      labels={{choose: t("Choose file"), replace: t("Choose another file"), drop: t("Drop a file here or choose one."), detail: chosen => fileSize(chosen.size, locale)}}/>
    {source && target && <div className="ps-actions">
      <span role="status">{target.version ? t("Ready to update {title} from version {version}.", {title: target.title, version: target.version})
        : t("Ready to create {title}.", {title: source.title})}</span>
      <button type="button" className="ps-primary btn btn-primary" disabled={busy} onClick={() => void apply()}>{t("Import field group")}</button>
    </div>}
  </section>;
}

export function TypeToolsScreen({context}: {context: DeskScreenContext}) {
  const t = useMessages(typesMessages);
  const locationLabel = useLocationLabel();
  const types = context.types.filter(type => type.key !== reusableSectionType);
  const [selected, setSelected] = useState(types[0]?.type_id ?? "");
  const {groups} = useFieldGroups(context.types);
  const others = groups.filter(group => group.location !== "type");
  const [group, setGroup] = useState("");
  const chosen = others.find(candidate => `${candidate.location}/${candidate.key}` === group) ?? others[0];
  return <main className="ps-main ps-types" id="main">
    <ScreenHeader title={t("Import and export")}/>
    <div className="ps-types-tools">
      <section className="ps-types-panel" aria-labelledby="schema-transfer">
        <h2 id="schema-transfer">{t("Content type schemas")}</h2>
        <label>{t("Content type")}<select aria-label={t("Content type")} className="form-select ps-types-short" value={selected} onChange={event => setSelected(event.target.value)}>
          {types.map(type => <option key={type.type_id} value={type.type_id}>{type.label}</option>)}
        </select></label>
        <TypeTools selected={selected} maxBytes={context.session.max_schema_transfer_bytes} disabled={false} onApplied={schema => { setSelected(schema.definition.type_id); context.reloadTypes(); }}/>
      </section>
      <section className="ps-types-panel" aria-labelledby="field-group-export">
        <h2 id="field-group-export">{t("Export a field group")}</h2>
        {others.length ? <div className="ps-actions">
          <label>{t("Field group")}<select aria-label={t("Field group")} className="form-select" value={chosen ? `${chosen.location}/${chosen.key}` : ""} onChange={event => setGroup(event.target.value)}>
            {others.map(candidate => <option key={`${candidate.location}/${candidate.key}`} value={`${candidate.location}/${candidate.key}`}>
              {candidate.title} · {locationLabel(candidate)}</option>)}
          </select></label>
          <button type="button" className="rc-button" disabled={!chosen} onClick={() => chosen && void exportGroup(chosen)}>{t("Download JSON")}</button>
        </div> : <p className="ps-muted">{t("No field groups outside content types yet.")}</p>}
      </section>
      <FieldGroupImport maxBytes={context.session.max_field_group_transfer_bytes}/>
    </div>
  </main>;
}
