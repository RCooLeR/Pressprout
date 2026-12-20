import {useState} from "react";
import type {ChangeEvent, FormEvent} from "react";
import {api, APIError, errorText, parseJSON} from "./api";
import type {Definition, TypeSchema} from "./api";
import {newID} from "./blocks";
import {useDeskLanguage, useMessages} from "./desk-language";
import {isTypeToolsMessage, typeToolsMessages} from "./type-tools-messages";
import type {TypeToolsMessage} from "./type-tools-messages";

type SchemaExport = {format: string; version: number; source_schema_version: number; definition: Definition;};
type SchemaPlan = {
  action: "create" | "update" | "unchanged" | "conflict";
  type_id: string;
  current_version?: number;
  conflicts?: {code: string; field_id?: string;}[];
  schema?: TypeSchema;
};

const explanations: Readonly<Record<string, TypeToolsMessage>> = {
  type_id_unavailable: "The type ID is already registered. Choose a different destination ID.",
  type_name_in_use: "This namespace and key already belong to another type. Select its destination ID to update it.",
  type_registration_pending: "This type registration is incomplete. Finish registration before importing a schema.",
  type_identity_mismatch: "The label, namespace, or key differs from the registered type.",
  required_field_added: "A new field would be required for existing content.",
  field_contract_changed: "An existing field changes its value contract.",
  choice_contract_narrowed: "An existing field would stop accepting previously valid choice values.",
  field_removed: "An existing field would be removed.",
  schema_update_pending: "A different schema update is already in progress.",
};

type ToolsProblem = {detail: string; status?: number};

function importProblem(error: unknown): ToolsProblem {
  return {detail: errorText(error), status: error instanceof APIError ? error.status : undefined};
}

function ProblemNotice({problem}: {problem?: ToolsProblem}) {
  const {locale} = useDeskLanguage();
  const t = useMessages(typeToolsMessages);
  if (!problem) return null;
  return <p className="ps-notice" role="alert">
    {isTypeToolsMessage(problem.detail) ? t(problem.detail) : <>
      {locale !== "en" && problem.status !== undefined && <>{t("API error ({status}).", {status: problem.status})} </>}
      <span lang="en">{problem.detail}</span>
    </>}
  </p>;
}

/** Registers a content type by label, namespace and key; the namespace and key are its identity. */
export function TypeRegistration({disabled, onCreated}: {disabled: boolean; onCreated: (schema: TypeSchema) => void}) {
  const t = useMessages(typeToolsMessages);
  const [identity, setIdentity] = useState(() => ({type_id: newID(), label: "", namespace: "site", key: ""}));
  const [busy, setBusy] = useState(false);
  const [notice, setNotice] = useState<TypeToolsMessage | "">("");
  const [problem, setProblem] = useState<ToolsProblem>();

  const register = async (event: FormEvent) => {
    event.preventDefault(); setBusy(true); setProblem(undefined); setNotice("");
    try {
      const result = await api<TypeSchema>("/types", "POST", {...identity, fields: []});
      setIdentity({type_id: newID(), label: "", namespace: "site", key: ""});
      setNotice("Content type created.");
      onCreated(result);
    } catch (error) { setProblem(importProblem(error)); }
    finally { setBusy(false); }
  };

  return <div className="ps-panel ps-type-tools">
    <ProblemNotice problem={problem}/>
    {notice && <p className="ps-notice ps-success" role="status">{t(notice)}</p>}
    <form onSubmit={event => void register(event)}>
      <div className="ps-form-row">
        <label>{t("Type label")}<input value={identity.label} required maxLength={255} disabled={busy || disabled} onChange={event => setIdentity({...identity, label: event.target.value})} /></label>
        <label>{t("Namespace")}<input value={identity.namespace} required maxLength={64} disabled={busy || disabled} onChange={event => setIdentity({...identity, namespace: event.target.value})} /></label>
        <label>{t("Type key")}<input value={identity.key} required maxLength={64} disabled={busy || disabled} onChange={event => setIdentity({...identity, key: event.target.value})} /></label>
      </div>
      <div className="ps-actions"><button type="submit" className="ps-primary" disabled={busy || disabled}>{t("Create type")}</button></div>
    </form>
  </div>;
}

/** Exports a type's schema and imports a schema export after a reviewed preview. */
export function TypeTools({selected, disabled, onApplied, maxBytes}: {selected: string; disabled: boolean; onApplied: (schema: TypeSchema) => void; maxBytes?: number;}) {
  const t = useMessages(typeToolsMessages);
  const [source, setSource] = useState<SchemaExport | null>(null);
  const [destination, setDestination] = useState("");
  const [plan, setPlan] = useState<SchemaPlan | null>(null);
  const [busy, setBusy] = useState(false);
  const [notice, setNotice] = useState<TypeToolsMessage | "">("");
  const [problem, setProblem] = useState<ToolsProblem>();

  const read = async (event: ChangeEvent<HTMLInputElement>) => {
    const file = event.target.files?.[0];
    setSource(null); setDestination(""); setPlan(null); setNotice(""); setProblem(undefined);
    if (!file) return;
    setBusy(true);
    try {
      // Older servers predate the session limit and accepted 2 MiB plus framing.
      if (maxBytes === undefined && file.size > (2 << 20) + 4096) throw new Error("Choose a schema export no larger than 2 MiB.");
      if (maxBytes !== undefined && file.size > maxBytes) throw new Error(`Choose a schema export no larger than ${maxBytes} bytes.`);
      const parsed = parseJSON(await file.text()) as SchemaExport | null;
      if (parsed?.format !== "pressprout.schema" || parsed.version !== 1 || !parsed.definition?.type_id) {
        throw new Error("Select a supported Pressprout schema export.");
      }
      setSource(parsed);
    } catch (error) { setProblem(importProblem(error)); }
    finally { setBusy(false); }
  };

  const request = (preview: boolean, currentVersion?: number) => api<SchemaPlan>("/types/import", "POST", {
    ...source,
    ...(destination.trim() ? {target_type_id: destination.trim()} : {}),
    preview,
  }, currentVersion);

  const review = async (event: FormEvent) => {
    event.preventDefault(); setBusy(true); setPlan(null); setProblem(undefined); setNotice("");
    try { setPlan(await request(true)); }
    catch (error) { setProblem(importProblem(error)); }
    finally { setBusy(false); }
  };

  const apply = async () => {
    if (!plan || plan.action === "conflict") return;
    setBusy(true); setProblem(undefined); setNotice("");
    try {
      const result = await request(false, plan.current_version);
      if (result.schema) onApplied(result.schema);
      setPlan(null);
      setNotice(result.action === "unchanged" ? "The active schema already matches this export." : "Schema imported.");
    } catch (error) {
      setProblem(importProblem(error));
      // A preview is advisory. Reconcile a stale or occupied destination
      // against the server before offering another explicit write.
      if (error instanceof APIError && (error.status === 409 || error.status === 412)) {
        setPlan(null);
        try { setPlan(await request(true)); }
        catch (refreshError) { setProblem(importProblem(refreshError)); }
      }
    } finally { setBusy(false); }
  };

  return <div className="ps-panel ps-type-tools">
    <div className="ps-actions">
      {selected && <a href={`/api/v1/types/${encodeURIComponent(selected)}/export`}>{t("Export active schema")}</a>}
    </div>
    <ProblemNotice problem={problem}/>
    {notice && <p className="ps-notice ps-success" role="status">{t(notice)}</p>}
    <details>
      <summary>{t("Import a schema")}</summary>
      <form onSubmit={event => void review(event)}>
        <label>{t("Schema export file")}<input type="file" accept="application/json,.json" disabled={busy} onChange={event => void read(event)} /></label>
        {source && <>
          <p className="ps-muted"><bdi>{source.definition.label}</bdi> · {t("Source version {version}", {version: String(source.source_schema_version)})}</p>
          <label>{t("Destination type ID")}<input placeholder={source.definition.type_id} value={destination} disabled={busy} onChange={event => { setDestination(event.target.value); setPlan(null); }} /></label>
          <div className="ps-actions">
            <button type="button" disabled={busy} onClick={() => { setDestination(newID()); setPlan(null); }}>{t("Use a new ID")}</button>
            <button type="submit" disabled={busy}>{t("Review import")}</button>
          </div>
        </>}
        {plan?.action === "conflict" && <ul aria-label={t("Import conflicts")}>
          {plan.conflicts?.map(({code, field_id}) => <li key={`${code}:${field_id ?? ""}`}>
            {Object.hasOwn(explanations, code) ? t(explanations[code]) : <code>{code}</code>}
            {field_id && <> {t("Field ID")} <code>{field_id}</code></>}
          </li>)}
        </ul>}
        {plan && plan.action !== "conflict" && <div className="ps-actions">
          <span role="status">{t(plan.action === "create" ? "Ready to register a new type." : plan.action === "unchanged" ? "Matches the active schema." : "Ready to update the active schema.")}</span>
          <button type="button" className="ps-primary" disabled={busy || disabled} onClick={() => void apply()}>{t("Apply reviewed schema")}</button>
        </div>}
      </form>
    </details>
  </div>;
}
