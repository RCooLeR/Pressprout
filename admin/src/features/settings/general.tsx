import {useEffect, useId, useState} from "react";
import {FormActions, FormTable, FormTableRow, Notice, PostBox, ScreenHeader, Switch} from "@rcooler/react-admin";
import {api, errorText} from "../../api";
import type {Session} from "../../api";
import {useDeskLanguage, useMessages} from "../../desk-language";
import {useAdminPatternLabels} from "../../desk/admin-pattern-labels";
import {moduleOn} from "../../desk/modules";
import {deskHref} from "../../desk/router";
import {GeneralTimeRows, mergeGeneral, weekdayNames, generalBody, generalFingerprint, generalValid, toGeneralDraft} from "./general-time";
import type {GeneralDraft} from "./general-time";
import {operationsMessages} from "./operations-messages";
import {editingPath, generalPath, isVersionConflict, profileChange, profileFields, profileLengthValid, profileTextValid, readingPath, settingsRequest} from "./settings-api";
import type {EditingSettings, GeneralReceipt, ProfileField, ReadingReceipt} from "./settings-api";
import {settingsMessages} from "./settings-messages";
import {useVersionedForm} from "./ui/use-versioned-form";

interface GeneralOpsSettings {
  trusted_proxies: string;
  client_ip_header: string;
  news_publication_name: string;
  search_fallback_locale: string;
  content_fallback_locale: string;
  trace_every: number;
  trace_retention_minutes: number;
  backup_allow_download: boolean;
  maintenance_mode?: boolean;
  maintenance_message?: string;
  public_content_security_policy?: string;
  version: number;
}

type Profile = Record<ProfileField["key"], string>;
type Draft = Record<string, Profile>;

const toDraft = (saved: ReadingReceipt): Draft => Object.fromEntries(saved.locales.map(entry =>
  [entry.locale, {site_title: entry.site_title ?? "", tagline: entry.tagline ?? ""}]));
const fingerprint = (draft: Draft) => JSON.stringify(Object.entries(draft).sort(([a], [b]) => a.localeCompare(b)));
const fieldValid = (value: string, limit: number) => profileLengthValid(value, limit) && profileTextValid(value);
const request = settingsRequest<ReadingReceipt>(readingPath);
const generalRequest = settingsRequest<GeneralReceipt>(generalPath);

// General settings: the site address, each language's site title and tagline, which themes, feeds
// and structured data use (saved with Reading settings), and the administration email, time zone,
// date and time formats and week start (GET/PUT /site/general). One Save button stores both.
// Languages and the homepage belong to Reading settings.
export function GeneralSettings({session, onDirty, onBusy, refreshSession}: {
  session: Session; onDirty: (dirty: boolean) => void; onBusy: (busy: boolean) => void; refreshSession: () => Promise<void>;
}) {
  const t = useMessages(settingsMessages);
  const to = useMessages(operationsMessages);
  const {locale} = useDeskLanguage();
  const labels = useAdminPatternLabels();
  const collaborationOn = moduleOn(session, "collaboration");
  const [profileDirty, setProfileDirty] = useState(false), [timeDirty, setTimeDirty] = useState(false);
  const [profileBusy, setProfileBusy] = useState(false), [timeBusy, setTimeBusy] = useState(false);
  const [editingDirty, setEditingDirty] = useState(false), [editingBusy, setEditingBusy] = useState(false);
  const [opsSaved, setOpsSaved] = useState<GeneralOpsSettings>();
  const [maintenanceMode, setMaintenanceMode] = useState(false);
  const [maintenanceMessage, setMaintenanceMessage] = useState("");
  const [opsBusy, setOpsBusy] = useState(false);
  const [opsError, setOpsError] = useState("");
  const [opsSavedNow, setOpsSavedNow] = useState(false);
  const opsDirty = Boolean(opsSaved && (
    Boolean(opsSaved.maintenance_mode) !== maintenanceMode ||
    (opsSaved.maintenance_message ?? "") !== maintenanceMessage
  ));
  useEffect(() => {
    const controller = new AbortController();
    api<{settings: GeneralOpsSettings}>("/settings/operations", "GET", undefined, undefined, controller.signal).then(resp => {
      if (!controller.signal.aborted && resp?.settings) {
        setOpsSaved(resp.settings);
        setMaintenanceMode(Boolean(resp.settings.maintenance_mode));
        setMaintenanceMessage(resp.settings.maintenance_message ?? "");
      }
    }).catch(() => undefined);
    return () => controller.abort();
  }, []);
  useEffect(() => onDirty(profileDirty || timeDirty || editingDirty || opsDirty), [onDirty, profileDirty, timeDirty, editingDirty, opsDirty]);
  useEffect(() => onBusy(profileBusy || timeBusy || editingBusy || opsBusy), [onBusy, profileBusy, timeBusy, editingBusy, opsBusy]);
  const form = useVersionedForm<ReadingReceipt, Draft>({request, toDraft, fingerprint, onDirty: setProfileDirty, onBusy: setProfileBusy,
    isConflict: isVersionConflict});
  const editingForm = useVersionedForm<EditingSettings, {exclusive: boolean}>({
    request: settingsRequest<EditingSettings>(editingPath),
    toDraft: saved => ({exclusive: saved.exclusive_editing}),
    fingerprint: d => String(d.exclusive),
    onDirty: setEditingDirty,
    onBusy: setEditingBusy,
    isConflict: isVersionConflict,
  });
  // The desk shows times in the zone its session carries, so a saved change reads the session again
  // before the form continues. The settings are saved even when that read fails.
  const timeRequest: typeof generalRequest = async (method, body, version, signal) => {
    const receipt = await generalRequest(method, body, version, signal);
    if (method === "PUT") await refreshSession().catch(() => {});
    return receipt;
  };
  const time = useVersionedForm<GeneralReceipt, GeneralDraft>({request: timeRequest, toDraft: toGeneralDraft, fingerprint: generalFingerprint,
    onDirty: setTimeDirty, onBusy: setTimeBusy, isConflict: isVersionConflict});
  const {saved, draft, latest} = form;
  const [code, setCode] = useState("");
  const removed = Object.keys(draft ?? {}).filter(language => !saved?.locales.some(entry => entry.locale === language));
  const valid = !removed.length && !!draft && Object.values(draft).every(profile => profileFields.every(field => fieldValid(profile[field.key], field.limit))) &&
    !!time.draft && generalValid(time.draft);
  const origin = safeOrigin(session.public_origin);
  const pending = form.pending || time.pending || editingForm.pending || opsBusy;
  const dirty = form.dirty || time.dirty || (collaborationOn && editingForm.dirty) || opsDirty;
  const failed = [form.outcome, time.outcome, editingForm.outcome].find(outcome => outcome && !outcome.saved);
  const savedNow = !pending && !dirty && !failed && !opsError && (opsSavedNow || [form.outcome, time.outcome, editingForm.outcome].some(outcome => outcome?.saved));
  const clearOutcomes = () => { form.clearOutcome(); time.clearOutcome(); editingForm.clearOutcome(); setOpsError(""); setOpsSavedNow(false); };

  // The date and time settings save first: a failure there leaves the profile unsent.
  const save = async () => {
    clearOutcomes();
    if (opsDirty && Array.from(maintenanceMessage.trim()).length > 500) {
      setOpsError(to("The maintenance message cannot exceed 500 characters."));
      return;
    }
    if (time.dirty && !await time.save(current => generalBody(current))) return;
    if (form.dirty && !await form.save((current, baseline) => ({
      default_locale: baseline.default_locale,
      locales: baseline.locales.map(entry => ({locale: entry.locale, content_id: entry.content_id,
        site_title: profileChange(current[entry.locale]?.site_title, entry.site_title),
        tagline: profileChange(current[entry.locale]?.tagline, entry.tagline)})),
    }))) return;
    if (collaborationOn && editingForm.dirty && !await editingForm.save(current => ({exclusive_editing: current.exclusive}))) return;
    if (opsDirty && opsSaved) {
      setOpsBusy(true);
      try {
        const savedOps = await api<{settings: GeneralOpsSettings}>("/settings/operations", "PUT", {
          expected_version: opsSaved.version,
          trusted_proxies: opsSaved.trusted_proxies,
          client_ip_header: opsSaved.client_ip_header,
          news_publication_name: opsSaved.news_publication_name,
          search_fallback_locale: opsSaved.search_fallback_locale,
          content_fallback_locale: opsSaved.content_fallback_locale,
          trace_every: opsSaved.trace_every,
          trace_retention_minutes: opsSaved.trace_retention_minutes,
          backup_allow_download: opsSaved.backup_allow_download,
          maintenance_mode: maintenanceMode,
          maintenance_message: maintenanceMessage,
          public_content_security_policy: opsSaved.public_content_security_policy ?? "",
        });
        setOpsSaved(savedOps.settings);
        setMaintenanceMode(Boolean(savedOps.settings.maintenance_mode));
        setMaintenanceMessage(savedOps.settings.maintenance_message ?? "");
        setOpsSavedNow(true);
      } catch (err) {
        setOpsError(errorText(err));
      } finally {
        setOpsBusy(false);
      }
    }
  };
  const changeEmail = async (action: "confirm" | "resend" | "cancel") => {
    clearOutcomes();
    if (await time.save(current => ({...generalBody(current), admin_email_action:action,
      admin_email_code:action === "confirm" ? code.trim() : undefined}))) setCode("");
  };
  const keepMine = () => form.keepMine((current, previous, newest) => {
    const before = toDraft(previous), after = toDraft(newest);
    const merged: Draft = Object.fromEntries(Object.entries(after).map(([language, profile]) => [language, Object.fromEntries(profileFields.map(field => {
      const mine = current[language]?.[field.key];
      return [field.key, mine !== undefined && mine !== (before[language]?.[field.key] ?? "") ? mine : profile[field.key]];
    })) as Profile]));
    for (const [language, profile] of Object.entries(current)) {
      if (!after[language] && profileFields.some(field => profile[field.key] !== before[language]?.[field.key])) {
        merged[language] = profile;
      }
    }
    return merged;
  });

  return <main id="main" className="ps-main ps-settings-screen" lang={locale}>
    <ScreenHeader title={t("General settings")}>
      {savedNow && <Notice tone="success" dismissLabel={labels.dismiss} onDismiss={clearOutcomes}>{t("Settings saved.")}</Notice>}
      {time.outcome?.saved && (form.conflict || (form.outcome && !form.outcome.saved)) &&
        <Notice tone="success">{t("Email and date settings saved. Site titles and taglines were not saved.")}</Notice>}
      {failed && !failed.saved && <Notice tone="error">{t("Could not save these settings.")} <span lang="en">{errorText(failed.error)}</span></Notice>}
      {opsError && <Notice tone="error">{t("Could not save these settings.")} <span lang="en">{opsError}</span></Notice>}
      {(form.loadFailed || time.loadFailed) && <Notice tone="error">
        <p>{t("Could not load these settings.")}</p>
        <button type="button" className="rc-button" onClick={() => { if (form.loadFailed) form.retry(); if (time.loadFailed) time.retry(); }}>{t("Retry")}</button>
      </Notice>}
      {(form.conflict || time.conflict) && <Notice tone="warning">
        <p>{t("These settings changed elsewhere. Your edits are still here.")}</p>
        {((form.conflict && !latest) || (time.conflict && !time.latest)) && <button type="button" className="rc-button" disabled={pending}
          onClick={() => { if (form.conflict && !latest) void form.review(); if (time.conflict && !time.latest) void time.review(); }}>{t("Review saved settings")}</button>}
      </Notice>}
    </ScreenHeader>
    {(!draft || !time.draft) && !form.loadFailed && !time.loadFailed && <p role="status">{t("Loading settings…")}</p>}
    {draft && removed.map(language => <PostBox key={language} title={t("Removed language: {language}", {language})}>
      <p role="alert">{t("This language was removed. Copy any text you need before discarding these edits.")}</p>
      {profileFields.map(field => <p key={field.key}>{t(field.label)} <bdi lang={language}>{draft[language][field.key]}</bdi></p>)}
      <button type="button" className="rc-button" onClick={() => form.setDraft(previous => {
        const next = {...previous};
        delete next[language];
        return next;
      })}>{t("Discard edits for {language}", {language})}</button>
    </PostBox>)}
    {time.saved?.pending_admin_email && <PostBox title={t("Pending administration email")}>
      <p role="status">{t("Enter the code sent to {email} within 24 hours. The current address stays active until confirmation.", {email:time.saved.pending_admin_email})}</p>
      <fieldset disabled={pending || time.dirty || time.conflict}>
        <label>{t("Confirmation code")} <input value={code} autoComplete="off" onChange={event => setCode(event.target.value)}/></label>
        <div className="ps-actions">
          <button type="button" className="rc-button" disabled={!code.trim()} onClick={() => void changeEmail("confirm")}>{t("Confirm address")}</button>
          <button type="button" className="rc-button" onClick={() => void changeEmail("resend")}>{t("Resend code")}</button>
          <button type="button" className="rc-button" onClick={() => void changeEmail("cancel")}>{t("Cancel address change")}</button>
        </div>
      </fieldset>
    </PostBox>}
    {draft && saved && time.draft && <form onSubmit={event => { event.preventDefault(); if (valid && dirty && !pending && !form.conflict && !time.conflict) void save(); }}>
      <FormTable>
        {origin && <FormTableRow label={t("Site address")} description={t("The public address readers use. The server sets it at start-up with --public-origin.")}>
          {() => <a href={origin} target="_blank" rel="noreferrer"><bdi>{origin}</bdi></a>}
        </FormTableRow>}
        <FormTableRow label={t("Languages")} description={<a href={deskHref("settings/languages")}>{t("Manage languages, URL codes, and site titles in Languages settings.")}</a>}>
          {() => <ul className="ps-settings-chips">
            {saved.locales.map(entry => <li key={entry.locale}><bdi>{entry.locale === saved.default_locale ?
              t("{language} (default)", {language: entry.locale}) : entry.locale}</bdi></li>)}
          </ul>}
        </FormTableRow>
        {saved.locales.map(entry => <FormTableRow key={entry.locale} group disabled={pending}
          label={t("Site profile for {language}", {language: entry.locale})}
          description={t("Each language has its own title and tagline. Leave a field empty to use the theme's default.")}>
          {() => <div className="ps-settings-profile">
            {profileFields.map(field => <ProfileInput key={field.key} field={field} language={entry.locale}
              value={draft[entry.locale]?.[field.key] ?? ""}
              onChange={value => form.setDraft(previous => previous && {...previous,
                [entry.locale]: {...(previous[entry.locale] ?? {site_title: "", tagline: ""}), [field.key]: value}})}/>)}
          </div>}
        </FormTableRow>)}
        <GeneralTimeRows draft={time.draft} disabled={pending} previewLocale={saved.default_locale || locale}
          onChange={change => time.setDraft(previous => previous && {...previous, ...change})}/>
        {collaborationOn && editingForm.draft && <FormTableRow label={t("Exclusive editing")}
          description={t("One editor at a time changes an article. The server refuses saves from other accounts, integration keys and agents while that editor has it open; others can take over.")}>
          {control => <Switch {...control} checked={editingForm.draft!.exclusive} disabled={pending} onText={t("On")} offText={t("Off")}
            onChange={checked => editingForm.setDraft(previous => previous && {...previous, exclusive: checked})}/>}
        </FormTableRow>}
        {opsSaved && <>
          <FormTableRow label={to("Maintenance mode")} description={to("Visitors receive a maintenance notice (HTTP 503). Staff can still edit in the Desk. Signed-in staff can bypass the notice only when the Desk and public site share a hostname.")} group>
            {() => <label style={{display: "inline-flex", alignItems: "center", gap: "0.5rem"}}>
              <input type="checkbox" className="form-check-input" checked={maintenanceMode} disabled={pending}
                onChange={event => setMaintenanceMode(event.target.checked)}/>
              <span>{to("Enable maintenance mode for anonymous visitors")}</span>
            </label>}
          </FormTableRow>
          {maintenanceMode && <FormTableRow label={to("Maintenance message")} description={to("Optional message shown on the 503 maintenance page (up to 500 characters).")}>
            {control => <textarea {...control} className="form-control" rows={3} value={maintenanceMessage} disabled={pending}
              onChange={event => setMaintenanceMessage(event.target.value)}/>}
          </FormTableRow>}
        </>}
      </FormTable>
      <FormActions>
        <button type="submit" className="ps-primary btn btn-primary" disabled={pending || !dirty || !valid || form.conflict || time.conflict}>{t("Save changes")}</button>
      </FormActions>
    </form>}
    {time.conflict && time.latest && <PostBox title={t("Latest saved date and time settings")} className="ps-settings-latest">
      <p>{t("Timezone")}: <bdi>{time.latest.time_zone}</bdi> · {t("Date format")}: <code>{time.latest.date_format}</code> · {t("Time format")}: <code>{time.latest.time_format}</code></p>
      <p>{t("Week starts on")}: {weekdayNames(locale)[time.latest.week_start]}</p>
      {time.latest.admin_email && <p>{t("Administration email address")}: <bdi>{time.latest.admin_email}</bdi></p>}
      <div className="ps-actions">
        <button type="button" className="rc-button" onClick={() => time.keepMine(mergeGeneral)}>{t("Keep my changes")}</button>
        <button type="button" className="rc-button" onClick={time.takeLatest}>{t("Use saved settings")}</button>
      </div>
    </PostBox>}
    {form.conflict && latest && <PostBox title={t("Latest saved settings")} className="ps-settings-latest">
      <ul>{latest.locales.map(entry => <li key={entry.locale}><b><bdi>{entry.locale}</bdi></b>
        {profileFields.map(field => entry[field.key] && <p key={field.key}>{t(field.label)} <bdi lang={entry.locale}>{entry[field.key]}</bdi></p>)}
      </li>)}</ul>
      <div className="ps-actions">
        <button type="button" className="rc-button" onClick={keepMine}>{t("Keep my changes")}</button>
        <button type="button" className="rc-button" onClick={form.takeLatest}>{t("Use saved settings")}</button>
      </div>
    </PostBox>}
  </main>;
}

function ProfileInput({field, language, value, onChange}: {field: ProfileField; language: string; value: string; onChange: (value: string) => void}) {
  const t = useMessages(settingsMessages);
  const id = useId();
  const lengthValid = profileLengthValid(value, field.limit);
  const textValid = profileTextValid(value);
  const valid = lengthValid && textValid;
  return <div className="ps-settings-field">
    <label htmlFor={id}>{t(field.label)}</label>
    <input id={id} className="form-control" type="text" value={value} lang={language} aria-invalid={!valid} aria-describedby={`${id}-help`}
      onChange={event => onChange(event.target.value)}/>
    <p id={`${id}-help`} className={valid ? "rc-form-description" : "rc-form-error"} role={valid ? undefined : "status"}>
      {lengthValid && !textValid ? t("Enter text on one line or leave this field empty.") : t("Enter up to {limit} characters.", {limit: String(field.limit)})}
    </p>
  </div>;
}

function safeOrigin(value: string | undefined) {
  if (!value) return "";
  try {
    const url = new URL(value);
    return (url.protocol === "https:" || url.protocol === "http:") && !url.username && !url.password ? url.origin : "";
  } catch { return ""; }
}
