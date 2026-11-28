import {useId} from "react";
import {FormActions, FormTable, FormTableRow, Notice, PostBox, ScreenHeader} from "@rcooler/react-admin";
import {errorText} from "../../api";
import type {Session} from "../../api";
import {useDeskLanguage, useMessages} from "../../desk-language";
import {useAdminPatternLabels} from "../../desk/admin-pattern-labels";
import {deskHref} from "../../desk/router";
import {isVersionConflict, profileChange, profileFields, profileLengthValid, profileTextValid, readingPath, settingsRequest} from "./settings-api";
import type {ProfileField, ReadingReceipt} from "./settings-api";
import {settingsMessages} from "./settings-messages";
import {useVersionedForm} from "./ui/use-versioned-form";

type Profile = Record<ProfileField["key"], string>;
type Draft = Record<string, Profile>;

const toDraft = (saved: ReadingReceipt): Draft => Object.fromEntries(saved.locales.map(entry =>
  [entry.locale, {site_title: entry.site_title ?? "", tagline: entry.tagline ?? ""}]));
const fingerprint = (draft: Draft) => JSON.stringify(Object.entries(draft).sort(([a], [b]) => a.localeCompare(b)));
const fieldValid = (value: string, limit: number) => profileLengthValid(value, limit) && profileTextValid(value);
const request = settingsRequest<ReadingReceipt>(readingPath);

// General settings: the site address and each language's site title and tagline, which themes,
// feeds and structured data use. Languages and the homepage belong to Reading settings.
export function GeneralSettings({session, onDirty, onBusy}: {session: Session; onDirty: (dirty: boolean) => void; onBusy: (busy: boolean) => void}) {
  const t = useMessages(settingsMessages);
  const {locale} = useDeskLanguage();
  const labels = useAdminPatternLabels();
  const form = useVersionedForm<ReadingReceipt, Draft>({request, toDraft, fingerprint, onDirty, onBusy, isConflict: isVersionConflict});
  const {saved, draft, latest, outcome} = form;
  const valid = !!draft && Object.values(draft).every(profile => profileFields.every(field => fieldValid(profile[field.key], field.limit)));
  const origin = safeOrigin(session.public_origin);

  const save = () => form.save((current, baseline) => ({
    default_locale: baseline.default_locale,
    locales: baseline.locales.map(entry => ({locale: entry.locale, content_id: entry.content_id,
      site_title: profileChange(current[entry.locale]?.site_title, entry.site_title),
      tagline: profileChange(current[entry.locale]?.tagline, entry.tagline)})),
  }));
  const keepMine = () => form.keepMine((current, previous, newest) => {
    const before = toDraft(previous), after = toDraft(newest);
    return Object.fromEntries(Object.entries(after).map(([language, profile]) => [language, Object.fromEntries(profileFields.map(field => {
      const mine = current[language]?.[field.key];
      return [field.key, mine !== undefined && mine !== (before[language]?.[field.key] ?? "") ? mine : profile[field.key]];
    })) as Profile]));
  });

  return <main id="main" className="ps-main ps-settings-screen" lang={locale}>
    <ScreenHeader title={t("General settings")}>
      {outcome?.saved && <Notice tone="success" dismissLabel={labels.dismiss} onDismiss={form.clearOutcome}>{t("Settings saved.")}</Notice>}
      {outcome && !outcome.saved && <Notice tone="error">{t("Could not save these settings.")} <span lang="en">{errorText(outcome.error)}</span></Notice>}
      {form.loadFailed && <Notice tone="error">
        <p>{t("Could not load these settings.")}</p>
        <button type="button" className="rc-button" onClick={form.retry}>{t("Retry")}</button>
      </Notice>}
      {form.conflict && <Notice tone="warning">
        <p>{t("These settings changed elsewhere. Your edits are still here.")}</p>
        {!latest && <button type="button" className="rc-button" disabled={form.pending} onClick={() => void form.review()}>{t("Review saved settings")}</button>}
      </Notice>}
    </ScreenHeader>
    {!draft && !form.loadFailed && <p role="status">{t("Loading settings…")}</p>}
    {draft && saved && <form onSubmit={event => { event.preventDefault(); if (valid && form.dirty) void save(); }}>
      <FormTable>
        {origin && <FormTableRow label={t("Site address")} description={t("The public address readers use. The server sets it at start-up with --public-origin.")}>
          {() => <a href={origin} target="_blank" rel="noreferrer"><bdi>{origin}</bdi></a>}
        </FormTableRow>}
        <FormTableRow label={t("Languages")} description={<a href={deskHref("settings/reading")}>{t("Add languages and choose the default in Reading settings.")}</a>}>
          {() => <ul className="ps-settings-chips">
            {saved.locales.map(entry => <li key={entry.locale}><bdi>{entry.locale === saved.default_locale ?
              t("{language} (default)", {language: entry.locale}) : entry.locale}</bdi></li>)}
          </ul>}
        </FormTableRow>
        {saved.locales.map(entry => <FormTableRow key={entry.locale} group disabled={form.pending}
          label={t("Site profile for {language}", {language: entry.locale})}
          description={t("Each language has its own title and tagline. Leave a field empty to use the theme's default.")}>
          {() => <div className="ps-settings-profile">
            {profileFields.map(field => <ProfileInput key={field.key} field={field} language={entry.locale}
              value={draft[entry.locale]?.[field.key] ?? ""}
              onChange={value => form.setDraft(previous => previous && {...previous,
                [entry.locale]: {...(previous[entry.locale] ?? {site_title: "", tagline: ""}), [field.key]: value}})}/>)}
          </div>}
        </FormTableRow>)}
      </FormTable>
      <FormActions>
        <button type="submit" className="ps-primary btn btn-primary" disabled={form.pending || !form.dirty || !valid || form.conflict}>{t("Save changes")}</button>
      </FormActions>
    </form>}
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
