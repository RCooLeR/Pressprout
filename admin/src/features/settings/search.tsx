import {FormActions, FormTable, FormTableRow, Notice, PostBox, ScreenHeader} from "@rcooler/react-admin";
import {formatDeskDateTime} from "../../desk-time";
import {errorText} from "../../api";
import type {JSONInteger} from "../../api";
import {useDeskLanguage, useMessages} from "../../desk-language";
import {useAdminPatternLabels} from "../../desk/admin-pattern-labels";
import {isVersionConflict, settingsRequest} from "./settings-api";
import {settingsMessages} from "./settings-messages";
import {searchMessages} from "./search-messages";
import {useVersionedForm} from "./ui/use-versioned-form";

type Mode = "runtime" | "keyword" | "hybrid";
type Draft = {mode: Mode; profile_id: string};
interface SearchReceipt extends Draft {
  version: JSONInteger;
  runtime_profile?: {id: string; model: string; dimensions: number};
  effective_mode: "keyword" | "hybrid";
  reason: string;
  indexes: {locale: string; ready: boolean; last_successful_build?: string}[];
}
const toDraft = (saved: SearchReceipt): Draft => ({mode: saved.mode, profile_id: saved.profile_id});
const fingerprint = (draft: Draft) => `${draft.mode}/${draft.profile_id}`;
const request = settingsRequest<SearchReceipt>("/site/search");

export function SearchSettings({onDirty, onBusy}: {onDirty: (dirty: boolean) => void; onBusy: (busy: boolean) => void}) {
  const t = useMessages(searchMessages), common = useMessages(settingsMessages);
  const {locale} = useDeskLanguage();
  const labels = useAdminPatternLabels();
  const form = useVersionedForm<SearchReceipt, Draft>({request, toDraft, fingerprint, onDirty, onBusy, isConflict: isVersionConflict});
  const {draft, saved, latest, outcome} = form;
  const profile = saved?.runtime_profile;
  const valid = draft?.mode !== "hybrid" || Boolean(profile && draft.profile_id === profile.id);
  const modeLabel = (mode: Mode) => mode === "runtime" ? t("Use server configuration") : mode === "hybrid" ? t("Ranked search") : t("Keyword only");
  const diagnostic = (reason: string) => {
    switch (reason) {
      case "profile_unavailable": return t("The selected profile is no longer available. Choose the server's current profile or use keyword search.");
      case "index_unavailable": return t("The vector index is unavailable. Readers receive keyword results.");
      case "index_unready": return t("The index is not ready. Readers receive keyword results until indexing completes.");
      case "index_partial": return t("Ranked search is available in some languages. Other languages use keyword search.");
      case "index_ready": return t("The index is ready. Model failures and busy requests still use keyword results.");
      case "keyword_only": return t("Keyword search is enabled for this host.");
      default: return t("No embedding profile is configured on this server.");
    }
  };

  return <main id="main" className="ps-main ps-settings-screen" lang={locale}>
    <ScreenHeader title={t("Search settings")}>
      {outcome?.saved && <Notice tone="success" dismissLabel={labels.dismiss} onDismiss={form.clearOutcome}>{common("Settings saved.")}</Notice>}
      {outcome && !outcome.saved && <Notice tone="error">{common("Could not save these settings.")} <span lang="en">{errorText(outcome.error)}</span></Notice>}
      {form.loadFailed && <Notice tone="error"><p>{common("Could not load these settings.")}</p><button type="button" className="rc-button" onClick={form.retry}>{common("Retry")}</button></Notice>}
      {form.conflict && <Notice tone="warning"><p>{common("These settings changed elsewhere. Your edits are still here.")}</p>
        {!latest && <button type="button" className="rc-button" disabled={form.pending} onClick={() => void form.review()}>{common("Review saved settings")}</button>}
      </Notice>}
    </ScreenHeader>
    {!draft && !form.loadFailed && <p role="status">{common("Loading settings…")}</p>}
    {draft && <form onSubmit={event => {
      event.preventDefault();
      if (valid && form.dirty) void form.save(() => ({...draft, profile_id: draft.mode === "hybrid" ? draft.profile_id : ""}));
    }}>
      <FormTable>
        <FormTableRow label={t("Search mode")}>
          {control => <select {...control} className="form-select" value={draft.mode} disabled={form.pending} onChange={event => {
            const mode = event.target.value as Mode;
            form.setDraft({mode, profile_id: mode === "hybrid" ? profile?.id ?? "" : ""});
          }}>
            <option value="runtime">{t("Use server configuration")}</option>
            <option value="keyword">{t("Keyword only")}</option>
            <option value="hybrid" disabled={!profile}>{t("Ranked search")}</option>
          </select>}
        </FormTableRow>
        <FormTableRow label={t("Embedding profile")}>
          {control => profile ? <select {...control} className="form-select" value={draft.mode === "hybrid" ? draft.profile_id : profile.id}
            disabled={form.pending || draft.mode !== "hybrid"} onChange={event => form.setDraft({...draft, profile_id: event.target.value})}>
            {draft.mode === "hybrid" && draft.profile_id !== profile.id && <option value={draft.profile_id}>{t("Unavailable profile")}</option>}
            <option value={profile.id}>{profile.model} · {new Intl.NumberFormat(locale).format(profile.dimensions)}</option>
          </select> : <p>{t("No embedding profile is configured on this server.")}</p>}
        </FormTableRow>
        {saved && <FormTableRow label={t("Current search")}>
          {() => <div><p>{saved.effective_mode === "hybrid" ? t("Ranked search") : t("Keyword search")}</p><p role="status">{diagnostic(saved.reason)}</p></div>}
        </FormTableRow>}
        {saved && saved.indexes.length > 0 && <FormTableRow label={t("Index readiness")}>
          {() => <ul>{saved.indexes.map(index => <li key={index.locale}>{index.locale}: {index.ready ? t("Ready") : t("Not ready")}{index.ready && <> · {t("Last successful build")} {index.last_successful_build ? <time dateTime={index.last_successful_build}>{formatDeskDateTime(index.last_successful_build, locale)}</time> : "—"}</>}</li>)}</ul>}
        </FormTableRow>}
      </FormTable>
      <p className="ps-settings-note">{t("Changes apply on every server. Connection credentials and installed models are managed by the server operator.")}</p>
      <FormActions><button type="submit" className="ps-primary btn btn-primary" disabled={form.pending || !form.dirty || !valid || form.conflict}>{common("Save changes")}</button></FormActions>
    </form>}
    {form.conflict && latest && <PostBox title={common("Latest saved settings")} className="ps-settings-latest">
      <p>{t("Desired mode: {mode}", {mode: modeLabel(latest.mode)})}</p>
      <div className="ps-actions"><button type="button" className="rc-button" onClick={() => form.keepMine()}>{common("Keep my changes")}</button>
        <button type="button" className="rc-button" onClick={form.takeLatest}>{common("Use saved settings")}</button></div>
    </PostBox>}
  </main>;
}
