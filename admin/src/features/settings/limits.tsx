import {useEffect} from "react";
import {FormActions, FormTable, FormTableRow, NavTabs, Notice, PostBox, ScreenHeader} from "@rcooler/react-admin";
import {api, APIError, errorText} from "../../api";
import {useDeskLanguage, useMessages} from "../../desk-language";
import {useAdminPatternLabels} from "../../desk/admin-pattern-labels";
import {deskHref, navigate} from "../../desk/router";
import {limitsMessages} from "./limits-messages";
import {
  draftToLimitsPayload, fingerprintLimits, limitFields, limitFieldTab, limitsTab, limitsTabLabels, limitsTabs,
  toLimitsDraft, validateLimitsDraft,
} from "./limits-model";
import type {LimitFieldKey, LimitsDraft, LimitsResponse, LimitsTab} from "./limits-model";
import {settingsMessages} from "./settings-messages";
import {useVersionedForm} from "./ui/use-versioned-form";
import type {FetchResource} from "./ui/use-versioned-form";

export {limitsTab, limitsTabs};
export type {LimitsTab};

type VersionedLimitsResponse = LimitsResponse & {version: number};

const withVersion = (data: LimitsResponse): VersionedLimitsResponse => ({...data, version: data.settings.version});

const limitsRequest: FetchResource<VersionedLimitsResponse> = (method, body, _version, signal) =>
  api<LimitsResponse>("/settings/limits", method, body, undefined, signal).then(withVersion);

function isLimitsConflict(error: unknown): boolean {
  return error instanceof APIError && (error.status === 409 || error.status === 412);
}

// Switching tabs within Settings › Limits keeps unsaved edits on screen without triggering the leave guard.
function useLimitsTabLinks() {
  useEffect(() => {
    const path = deskHref("settings/limits");
    const onClick = (event: MouseEvent) => {
      if (event.defaultPrevented || event.button !== 0 || event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) return;
      const anchor = event.target instanceof Element ? event.target.closest("a[href]") : null;
      if (!(anchor instanceof HTMLAnchorElement) || (anchor.target && anchor.target !== "_self") || anchor.hasAttribute("download")) return;
      const url = new URL(anchor.href, window.location.href);
      if (url.origin !== window.location.origin || url.pathname !== path) return;
      event.preventDefault();
      navigate(url.pathname + url.search, {force: true});
    };
    document.addEventListener("click", onClick, true);
    return () => document.removeEventListener("click", onClick, true);
  }, []);
}

export function LimitsSettingsScreen({tab, onDirty, onBusy, refreshSession}: {
  tab: LimitsTab;
  onDirty: (dirty: boolean) => void;
  onBusy: (busy: boolean) => void;
  refreshSession?: () => Promise<void>;
}) {
  const t = useMessages(limitsMessages);
  const ts = useMessages(settingsMessages);
  const {locale} = useDeskLanguage();
  const labels = useAdminPatternLabels();
  const form = useVersionedForm<VersionedLimitsResponse, LimitsDraft>({
    request: limitsRequest,
    toDraft: response => toLimitsDraft(response.settings),
    fingerprint: fingerprintLimits,
    onDirty,
    onBusy,
    isConflict: isLimitsConflict,
  });
  const {draft, saved, latest, outcome} = form;
  useLimitsTabLinks();

  useEffect(() => {
    if (outcome?.saved) {
      void refreshSession?.().catch(() => {});
    }
  }, [outcome, refreshSession]);

  const issues = draft && saved ? validateLimitsDraft(draft, saved.bounds) : {};
  const issueKeys = Object.keys(issues) as LimitFieldKey[];
  const invalid = issueKeys.length > 0;
  const elsewhere = [...new Set(issueKeys.map(key => limitFieldTab[key]))].filter(other => other !== tab);
  const saveError = outcome && !outcome.saved ? outcome.error : undefined;
  const visibleFields = limitFields.filter(field => field.tab === tab);
  const isAtDefaults = Boolean(draft && saved && fingerprintLimits(draft) === fingerprintLimits(toLimitsDraft(saved.defaults)));

  const update = (key: LimitFieldKey, value: string) => {
    form.clearOutcome();
    form.setDraft(previous => previous && {...previous, [key]: value});
  };

  return <main id="main" className="ps-main ps-settings-screen ps-limits-screen" lang={locale}>
    <ScreenHeader title={t("Limits settings")}>
      {outcome?.saved && <Notice tone="success" dismissLabel={labels.dismiss} onDismiss={form.clearOutcome}>{t("Site limits saved and applied live.")}</Notice>}
      {saveError !== undefined && <Notice tone="error">{ts("Could not save these settings.")} <span lang="en">{errorText(saveError)}</span></Notice>}
      {form.loadFailed && <Notice tone="error">
        <p>{ts("Could not load these settings.")}</p>
        <button type="button" className="rc-button" onClick={form.retry}>{ts("Retry")}</button>
      </Notice>}
      {form.conflict && <Notice tone="warning">
        <p>{ts("These settings changed elsewhere. Your edits are still here.")}</p>
        {!latest && <button type="button" className="rc-button" disabled={form.pending} onClick={() => void form.review()}>{ts("Review saved settings")}</button>}
      </Notice>}
    </ScreenHeader>

    <NavTabs label={t("Limits settings sections")} items={limitsTabs.map(key => ({
      key,
      label: t(limitsTabLabels[key]),
      href: deskHref("settings/limits", key === "media" ? undefined : {tab: key}),
      current: key === tab,
    }))}/>

    {!draft && !form.loadFailed && <p role="status">{ts("Loading settings…")}</p>}

    {draft && saved && <form className="ps-limits-form" onSubmit={event => {
      event.preventDefault();
      if (form.dirty && !invalid && !form.conflict) void form.save((current, previous) => draftToLimitsPayload(current, previous.settings.version));
    }}>
      <PostBox title={t(limitsTabLabels[tab])}>
        <FormTable>
          {visibleFields.map(field => {
            const range = saved.bounds[field.key];
            const issue = issues[field.key];
            const hint = range
              ? field.unit
                ? t("Range: {min}–{max} {unit} (default: {default})", {min: range.min, max: range.max, unit: t(field.unit), default: range.default})
                : t("Range: {min}–{max} (default: {default})", {min: range.min, max: range.max, default: range.default})
              : "";
            return <FormTableRow key={field.key} label={t(field.label)}
              description={<>{t(field.description)}{hint && <><br/><span className="ps-muted">{hint}</span></>}</>}
              error={issue ? <span role="status">{t(issue.key, issue.params)}</span> : undefined}>
              {control => <div style={{display: "flex", alignItems: "center", gap: "0.5rem"}}>
                <input {...control} type="number" inputMode="numeric" step={1} min={range?.min} max={range?.max}
                  className="form-control" style={{maxWidth: "10rem"}} disabled={form.pending}
                  value={draft[field.key]} aria-invalid={Boolean(issue)}
                  onChange={event => update(field.key, event.target.value)}/>
                {field.unit && <span className="ps-muted">{t(field.unit)}</span>}
              </div>}
            </FormTableRow>;
          })}
        </FormTable>
      </PostBox>

      {tab === "security" && <PostBox title={t("Related rate limits")}>
        <p className="ps-muted">{t("Comment rate limits are configured in Discussion settings; live sign-in lockouts and IP lists are managed in Security.")}</p>
        <div className="ps-actions">
          <a className="rc-button" href={deskHref("settings/discussion")}>{t("Open Discussion settings")}</a>
          <a className="rc-button" href={deskHref("security/rate-limits")}>{t("Open Security rate limits")}</a>
        </div>
      </PostBox>}

      {form.dirty && elsewhere.length > 0 && <p className="ps-seo-issue" role="status">
        {t("Fix invalid values on: {tabs}", {tabs: elsewhere.map(other => t(limitsTabLabels[other])).join(", ")})}
      </p>}

      <FormActions>
        <button type="submit" className="ps-primary btn btn-primary" disabled={form.pending || !form.dirty || invalid || form.conflict}>{ts("Save changes")}</button>
        <button type="button" className="rc-button" disabled={form.pending || isAtDefaults || form.conflict}
          onClick={() => { form.clearOutcome(); form.setDraft(toLimitsDraft(saved.defaults)); }}>{t("Reset to defaults")}</button>
        <span className="ps-settings-note">{t("Saves every tab together and applies live across servers.")}</span>
      </FormActions>
    </form>}

    {form.conflict && latest && <PostBox title={ts("Latest saved settings")} className="ps-settings-latest">
      <p>{t("Saved version {version}. Keep your edits on top of it, or use the saved settings.", {version: String(latest.settings.version)})}</p>
      <div className="ps-actions">
        <button type="button" className="rc-button" onClick={() => form.keepMine()}>{ts("Keep my changes")}</button>
        <button type="button" className="rc-button" onClick={form.takeLatest}>{ts("Use saved settings")}</button>
      </div>
    </PostBox>}
  </main>;
}
