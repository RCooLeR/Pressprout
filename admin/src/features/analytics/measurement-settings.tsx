import {useEffect, useState} from "react";
import {FormActions, FormTable, FormTableRow, Notice, ScreenHeader} from "@rcooler/react-admin";
import {api, APIError, errorText} from "../../api";
import {useDeskLanguage, useMessages} from "../../desk-language";
import {deskHref} from "../../desk/router";
import {analyticsMessages} from "./analytics-messages";
import {seoMessages} from "../seo/seo-messages";
import {typesMessages} from "../types/types-messages";
import {themesMessages} from "../themes/themes-messages";
import {measurementMessages} from "./measurement-messages";

type Setting = {enabled: boolean; measurement_id: string; version: number; default_article_slot: "present" | "missing" | "unknown"};

export function MeasurementSettings({onDirty, onBusy}: {onDirty: (dirty: boolean) => void; onBusy: (busy: boolean) => void}) {
  const t = useMessages(measurementMessages);
  const common = useMessages(analyticsMessages);
  const seo = useMessages(seoMessages);
  const types = useMessages(typesMessages);
  const themes = useMessages(themesMessages);
  const {locale} = useDeskLanguage();
  const [saved, setSaved] = useState<Setting>();
  const [enabled, setEnabled] = useState(false);
  const [id, setID] = useState("");
  const [attempt, setAttempt] = useState(0);
  const [pending, setPending] = useState(false);
  const [conflict, setConflict] = useState(false);
  const [error, setError] = useState<unknown>();
  const [success, setSuccess] = useState(false);
  const dirty = Boolean(saved && (saved.enabled !== enabled || saved.measurement_id !== id));
  const valid = (!enabled && id === "") || /^G-[A-Z0-9]{1,32}$/.test(id);

  useEffect(() => {
    const controller = new AbortController();
    api<Setting>("/measurement/settings", "GET", undefined, undefined, controller.signal).then(next => {
      if (!controller.signal.aborted) { setSaved(next); setEnabled(next.enabled); setID(next.measurement_id); setError(undefined); setConflict(false); }
    }, problem => { if (!controller.signal.aborted) setError(problem); });
    return () => controller.abort();
  }, [attempt]);
  useEffect(() => { onDirty(dirty); }, [dirty, onDirty]);
  useEffect(() => () => onDirty(false), [onDirty]);
  const save = async () => {
    if (!saved || !valid || pending || conflict) return;
    setPending(true); onBusy(true); setError(undefined); setSuccess(false);
    try {
      const next = await api<Setting>("/measurement/settings", "PUT", {enabled, measurement_id: id}, saved.version);
      setSaved(next); setEnabled(next.enabled); setID(next.measurement_id); setSuccess(true);
    } catch (problem) {
      if (problem instanceof APIError && problem.status === 409) { setError(undefined); setConflict(true); }
      else setError(problem);
    } finally { setPending(false); onBusy(false); }
  };
  const slot = saved?.default_article_slot === "present" ? t("The sample default article includes the measurement slot. Other templates may differ.")
    : saved?.default_article_slot === "missing" ? t("The sample default article has no measurement slot. Add .Measurement to your theme.")
    : t("Could not check the default article template.");
  return <main id="main" className="ps-main ps-analytics" lang={locale}>
    <ScreenHeader title={t("Google Analytics")}>
      {success && <Notice tone="success">{common("Settings saved.")}</Notice>}
      {conflict && <Notice tone="warning">
        <p>{seo("These settings changed elsewhere. Your edits are still here.")}</p>
        <button type="button" className="rc-button" disabled={pending} onClick={() => { setError(undefined); setSuccess(false); setAttempt(value => value + 1); }}>{types("Reload settings")} ({themes("Discard changes")})</button>
      </Notice>}
      {error !== undefined && <Notice tone="error">{common(saved && !conflict ? "Could not save the setting." : "Could not load the setting.")} <span lang="en">{errorText(error)}</span>
        {!saved && <button type="button" className="rc-button" onClick={() => setAttempt(value => value + 1)}>{common("Retry")}</button>}</Notice>}
    </ScreenHeader>
    {!saved && error === undefined && <p role="status">{common("Loading settings…")}</p>}
    {saved && <form onSubmit={event => {event.preventDefault(); if (dirty) void save();}}>
      <p>{t("Visitors choose whether to allow analytics. Advertising remains denied.")}</p>
      <p>{t("Only published articles without a query or fragment are eligible.")}</p>
      <Notice tone={saved.default_article_slot === "present" ? "info" : "warning"}>{slot}</Notice>
      <Notice tone="info">
        {t("Google Analytics works with the Consent banner when the Consent module is enabled.")}{" "}
        <a href={deskHref("analytics/consent")}>{t("Open Consent & services")}</a>
      </Notice>
      <FormTable>
        <FormTableRow label={t("Enable Google Analytics")}>
          {control => <input {...control} type="checkbox" checked={enabled} disabled={pending} onChange={event => setEnabled(event.target.checked)}/>}
        </FormTableRow>
        <FormTableRow label={t("Measurement ID")}>
          {control => <input {...control} className="form-control" lang="en" autoComplete="off" spellCheck={false} maxLength={34}
            value={id} disabled={pending} onChange={event => setID(event.target.value)}/>}
        </FormTableRow>
      </FormTable>
      <FormActions><button type="submit" className="ps-primary btn btn-primary" disabled={!dirty || !valid || pending || conflict}>{common("Save changes")}</button></FormActions>
    </form>}
  </main>;
}
