import {useEffect, useMemo, useState} from "react";
import {FormTableRow} from "@rcooler/react-admin";
import {useDeskLanguage, useMessages} from "../../desk-language";
import {dateFormatPresets, formatDate, timeFormatPresets, timeZoneChoices, validAdminEmail, validDateFormat, validTimeZone, zonedParts} from "./date-format";
import type {GeneralReceipt} from "./settings-api";
import {settingsMessages} from "./settings-messages";

// The WordPress General settings rows Pressprout keeps beside the site profile: administration
// email, time zone, date and time formats and the first day of the week.

export interface GeneralDraft {
  time_zone: string; date_format: string; time_format: string; week_start: string; admin_email: string;
  /** The Custom radio was chosen, so the format input shows even for a preset value. */
  customDate?: boolean; customTime?: boolean;
}

export const toGeneralDraft = (saved: GeneralReceipt): GeneralDraft => ({time_zone: saved.time_zone, date_format: saved.date_format,
  time_format: saved.time_format, week_start: String(saved.week_start), admin_email: saved.admin_email});
export const generalFingerprint = (draft: GeneralDraft) =>
  JSON.stringify([draft.time_zone, draft.date_format, draft.time_format, draft.week_start, draft.admin_email]);
export const generalValid = (draft: GeneralDraft) => validTimeZone(draft.time_zone) && validDateFormat(draft.date_format) &&
  validDateFormat(draft.time_format) && /^[0-6]$/.test(draft.week_start) && validAdminEmail(draft.admin_email.trim());
export const generalBody = (draft: GeneralDraft) => ({time_zone: draft.time_zone, date_format: draft.date_format,
  time_format: draft.time_format, week_start: Number(draft.week_start), admin_email: draft.admin_email.trim()});

export function mergeGeneral(current: GeneralDraft, previous: GeneralReceipt, latest: GeneralReceipt) {
  const before = toGeneralDraft(previous), merged = toGeneralDraft(latest);
  for (const field of ["time_zone", "date_format", "time_format", "week_start", "admin_email"] as const) {
    if (current[field] !== before[field]) merged[field] = current[field];
  }
  return merged;
}

export function weekdayNames(locale: string) {
  const format = new Intl.DateTimeFormat(locale, {weekday: "long", timeZone: "UTC"});
  // 29 November 2026 is a Sunday.
  return Array.from({length: 7}, (_, day) => format.format(new Date(Date.UTC(2026, 10, 29 + day))));
}

/** Ticks once a minute so the local time and the format previews stay current. */
function useMinute() {
  const [now, setNow] = useState(() => new Date());
  useEffect(() => {
    const timer = window.setInterval(() => setNow(new Date()), 60_000);
    return () => window.clearInterval(timer);
  }, []);
  return now;
}

export function GeneralTimeRows({draft, onChange, disabled, previewLocale}: {
  draft: GeneralDraft; onChange: (change: Partial<GeneralDraft>) => void; disabled: boolean; previewLocale: string;
}) {
  const t = useMessages(settingsMessages);
  const {locale} = useDeskLanguage();
  const now = useMinute();
  const zoneValid = validTimeZone(draft.time_zone);
  const parts = useMemo(() => zonedParts(now, zoneValid ? draft.time_zone : "UTC"), [now, zoneValid, draft.time_zone]);
  const utc = useMemo(() => zonedParts(now, "UTC"), [now]);
  const zones = useMemo(() => timeZoneChoices(draft.time_zone), [draft.time_zone]);
  const groups = useMemo(() => {
    const byRegion = new Map<string, string[]>();
    for (const zone of zones) {
      const region = zone.includes("/") ? zone.split("/")[0] : "";
      byRegion.set(region, [...(byRegion.get(region) ?? []), zone]);
    }
    return [...byRegion.entries()];
  }, [zones]);
  const weekdays = useMemo(() => weekdayNames(locale), [locale]);
  const preview = (format: string) => formatDate(parts, format, previewLocale);
  const emailValid = validAdminEmail(draft.admin_email.trim());

  return <>
    <FormTableRow label={t("Administration email address")}
      description={t("Site notices go to this address. When notifications are enabled, a new address must be confirmed before it receives notices.")}
      error={emailValid ? undefined : <span role="status">{t("Enter one address such as owner@example.com, or leave it empty.")}</span>}>
      {control => <input {...control} className="form-control ps-settings-email" type="email" value={draft.admin_email} disabled={disabled}
        autoComplete="off" spellCheck={false} onChange={event => onChange({admin_email: event.target.value})}/>}
    </FormTableRow>
    <FormTableRow label={t("Timezone")}
      description={<>
        <span className="ps-settings-clock">{t("Universal time is {time}.", {time: formatDate(utc, "Y-m-d H:i:s", "en")})}</span>{" "}
        {zoneValid && <span className="ps-settings-clock">{t("Local time is {time}.", {time: formatDate(parts, "Y-m-d H:i:s", "en")})}</span>}
        <br/>{t("Public dates, the content list's months and the calendar use this zone. Feeds and sitemaps keep UTC.")}
      </>}
      error={zoneValid ? undefined : <span role="status">{t("Choose a time zone from the list.")}</span>}>
      {control => <select {...control} className="form-select ps-settings-zone" value={draft.time_zone} disabled={disabled}
        onChange={event => onChange({time_zone: event.target.value})}>
        {groups.map(([region, members]) => region
          ? <optgroup key={region} label={region}>{members.map(zone => <option key={zone} value={zone}>{zone.slice(region.length + 1).replaceAll("_", " ")}</option>)}</optgroup>
          : members.map(zone => <option key={zone} value={zone}>{zone}</option>))}
      </select>}
    </FormTableRow>
    <FormatRow label={t("Date format")} presets={dateFormatPresets} value={draft.date_format} custom={Boolean(draft.customDate)}
      disabled={disabled} preview={preview} onChange={(value, custom) => onChange({date_format: value, customDate: custom})}/>
    <FormatRow label={t("Time format")} presets={timeFormatPresets} value={draft.time_format} custom={Boolean(draft.customTime)}
      disabled={disabled} preview={preview} onChange={(value, custom) => onChange({time_format: value, customTime: custom})}/>
    <FormTableRow label={t("Week starts on")} description={t("Calendars start their weeks on this day; themes can read it too.")}>
      {control => <select {...control} className="form-select ps-settings-week" value={draft.week_start} disabled={disabled}
        onChange={event => onChange({week_start: event.target.value})}>
        {weekdays.map((name, day) => <option key={day} value={String(day)}>{name}</option>)}
      </select>}
    </FormTableRow>
  </>;
}

function FormatRow({label, presets, value, custom, disabled, preview, onChange}: {
  label: string; presets: readonly string[]; value: string; custom: boolean; disabled: boolean;
  preview: (format: string) => string; onChange: (value: string, custom: boolean) => void;
}) {
  const t = useMessages(settingsMessages);
  const showCustom = custom || !presets.includes(value);
  const valid = validDateFormat(value);
  return <FormTableRow group disabled={disabled} label={label}
    description={t("Letters d j m n Y y F M D l format dates; H G h g i s a A format times. A backslash keeps the next letter as text.")}>
    {control => <div className="ps-settings-formats" aria-describedby={control["aria-describedby"]}>
      {presets.map(preset => <label key={preset} className="ps-settings-format">
        <input type="radio" className="form-check-input" checked={!showCustom && value === preset} onChange={() => onChange(preset, false)}/>
        <span className="ps-settings-format-sample">{preview(preset)}</span>
        <code>{preset}</code>
      </label>)}
      <label className="ps-settings-format">
        <input type="radio" className="form-check-input" checked={showCustom} onChange={() => onChange(value, true)}/>
        <span>{t("Custom:")}</span>
        <input type="text" className="form-control ps-settings-format-input" value={value} maxLength={64} spellCheck={false}
          aria-label={t("Custom {format}", {format: label.toLowerCase()})} aria-invalid={!valid}
          onFocus={() => onChange(value, true)} onChange={event => onChange(event.target.value, true)}/>
      </label>
      <p className="ps-settings-format-preview" role={valid ? undefined : "status"}>
        {valid ? <>{t("Preview:")} <strong>{preview(value)}</strong></> : t("Use at least one format letter, on one line, up to 64 characters.")}
      </p>
    </div>}
  </FormTableRow>;
}
