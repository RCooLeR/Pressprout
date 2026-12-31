import {useEffect, useRef, useState} from "react";
import {FormActions, Notice, PostBox, ScreenHeader, Switch} from "@rcooler/react-admin";
import {errorText} from "../../api";
import type {JSONInteger, Session} from "../../api";
import {moduleOn} from "../../desk/modules";
import {deskHref} from "../../desk/router";
import {useAdminPatternLabels} from "../../desk/admin-pattern-labels";
import {useDeskLanguage, useMessages} from "../../desk-language";
import {deskTimeZone} from "../../desk-time";
import {defineMessages, languageName} from "../../desk-language-packs";
import {formatDateTimeInput, zonedScheduleInstants} from "../../scheduling-time";
import {consentMessages} from "../analytics/consent-messages";
import {consentWizardMessages} from "../analytics/consent-wizard-messages";
import {providerMessages} from "../analytics/provider-messages";
import {modulesMessages} from "./modules-messages";
import {settingsMessages} from "./settings-messages";
import {isVersionConflict, settingsRequest} from "./settings-api";
import {useVersionedForm} from "./ui/use-versioned-form";

const messages = defineMessages("features/settings/announcements", [
  "Add announcement",
  "Dismissals", "Estimated browsers", "Refresh statistics",
  "Removing an announcement also deletes its statistics.",
  "Visitors see the first active message that matches the page and language. Move messages up to give them priority.",
  "No announcements yet.",
  "Top bar",
  "Corner card",
  "Dialog",
  "Inline in page",
  "Delay (seconds)",
  "Include subpages",
  "Show countdown",
  "Countries (ISO codes)",
  "Leave the path empty for all pages. Use / for the homepage.",
  "Title", "Message", "Link text", "Link URL", "Language", "All languages", "Path", "From", "To", "Display",
  "Draft", "Scheduled", "Active", "Expired", "Preview", "Remove", "Publish", "Cancel",
]);

type Announcement = {
  id?: string;
  title: string; message: string; link_label: string; link_url: string;
  enabled: boolean; placement: "bar" | "card" | "dialog" | "inline"; delay_seconds: number;
  locale: string; path: string; descendants: boolean; starts_at?: string; ends_at?: string;
  show_countdown?: boolean;
  countries?: string[];
};

function parseCountryCodes(raw: string): string[] | undefined {
  const codes = [...new Set(
    raw.split(/[\s,;]+/)
      .map(part => part.trim().toUpperCase())
      .filter(part => /^[A-Z]{2}$/.test(part)),
  )];
  return codes.length ? codes : undefined;
}
type Counts = Record<"views" | "clicks" | "dismissals" | "viewers" | "clickers" | "dismissers", JSONInteger>;
type Receipt = {items: Announcement[]; version: JSONInteger; tracking: boolean; statistics?: Record<string, Counts>};
type Row = {key: number; item: Announcement};
const request = settingsRequest<Receipt>("/site/announcements");
const toDraft = (saved: Receipt): Row[] => saved.items.map((item, key) => ({key, item}));
const items = (rows: Row[]) => rows.map(row => row.item);
const fingerprint = (rows: Row[]) => JSON.stringify(items(rows));
const empty: Announcement = {title: "", message: "", link_label: "", link_url: "", enabled: false,
  placement: "bar", delay_seconds: 0, locale: "", path: "", descendants: false};

function status(item: Announcement, now: number) {
  if (!item.enabled) return "Draft";
  if (item.ends_at && Date.parse(item.ends_at) <= now) return "Expired";
  if (item.starts_at && Date.parse(item.starts_at) > now) return "Scheduled";
  return "Active";
}

function AnnouncementReport({saved, statistics, session, disabled, onRefresh}: {
  saved: Receipt; statistics?: Record<string, Counts>; session: Session; disabled: boolean; onRefresh: () => void;
}) {
  const t = useMessages(messages);
  const modules = useMessages(modulesMessages);
  const wizard = useMessages(consentWizardMessages);
  const consent = useMessages(consentMessages);
  const report = useMessages(providerMessages);
  const {locale} = useDeskLanguage();
  const count = new Intl.NumberFormat(locale);
  const percent = new Intl.NumberFormat(locale, {style: "percent", maximumFractionDigits: 1});
  const ready = moduleOn(session, "analytics") && moduleOn(session, "consent");
  const stats = statistics ?? saved.statistics;
  const show = stats && saved.items.length > 0;
  return <section className="ps-announcement-report" aria-label={wizard("Announcement analytics")}>
    <div className="ps-actions">
      <strong>{wizard("Announcement analytics")}</strong>
      {show && <button type="button" className="rc-button" disabled={disabled}
        onClick={onRefresh}>{t("Refresh statistics")}</button>}
    </div>
    {!ready && <p className="ps-settings-note">
      <a href={deskHref("settings/modules")}>{modules("Modules")}</a> › {modules("Analytics")} + {modules("Consent")}
    </p>}
    {!saved.tracking && moduleOn(session, "consent") && <p className="ps-settings-note">
      {wizard("Paused")} · <a href={deskHref("analytics/consent")}>{consent("Services & Consent")}</a> › {wizard("Add service")} › {wizard("Announcement analytics")}
    </p>}
    {show && <div className="ps-announcement-scroll">
      <table>
        <thead><tr>
          <th scope="col">{modules("Announcements")}</th><th scope="col">{report("Views")}</th>
          <th scope="col">{report("Clicks")}</th><th scope="col">{t("Dismissals")}</th><th scope="col">{report("CTR")}</th>
        </tr></thead>
        <tbody>{saved.items.map((item, index) => {
          const counts = item.id ? stats?.[item.id] : undefined;
          const views = Number(counts?.views ?? 0);
          const clicks = Number(counts?.clicks ?? 0);
          const name = item.title || item.message.slice(0, 70);
          return <tr key={item.id ?? index}>
            <th scope="row"><span>{index + 1}. {item.id
              ? <a href={deskHref("analytics/announcements", {announcement: item.id})}>{name}</a>
              : name}</span><small>{t("Estimated browsers")}</small></th>
            <td data-label={report("Views")}>{count.format(views)}<small>{count.format(Number(counts?.viewers ?? 0))}</small></td>
            <td data-label={report("Clicks")}>{count.format(clicks)}<small>{count.format(Number(counts?.clickers ?? 0))}</small></td>
            <td data-label={t("Dismissals")}>{count.format(Number(counts?.dismissals ?? 0))}<small>{count.format(Number(counts?.dismissers ?? 0))}</small></td>
            <td data-label={report("CTR")}>{views ? percent.format(clicks / views) : "—"}</td>
          </tr>;
        })}</tbody>
      </table>
    </div>}
  </section>;
}

function AnnouncementBox({row, index, languages, pending, now, change, remove, up, down}: {
  row: Row; index: number; languages: string[]; pending: boolean; now: number;
  change: (patch: Partial<Announcement>) => void; remove: () => void;
  up: (() => void) | undefined; down: (() => void) | undefined;
}) {
  const t = useMessages(messages);
  const labels = useAdminPatternLabels();
  const [collapsed, setCollapsed] = useState(index > 0);
  const item = row.item;
  const serializedCountries = (item.countries ?? []).join(", ");
  const [countriesText, setCountriesText] = useState(serializedCountries);
  useEffect(() => {
    setCountriesText(current => (parseCountryCodes(current) ?? []).join(", ") === serializedCountries ? current : serializedCountries);
  }, [serializedCountries]);
  const state = status(item, now);
  const title = item.title || item.message.slice(0, 70) || t("Add announcement");
  return <PostBox title={(index + 1) + ". " + title} labels={labels.postBox} collapsed={collapsed}
    onToggle={() => setCollapsed(!collapsed)} onReveal={() => setCollapsed(false)}
    movable onMoveUp={pending ? undefined : up} onMoveDown={pending ? undefined : down}
    actions={<span className={state === "Active" ? "ps-badge" : "ps-badge is-pending"}>{t(state)}</span>}>
    <fieldset className="ps-announcement-fields" disabled={pending}>
      <label>{t("Title")}
        <input value={item.title} maxLength={100} autoFocus={row.key < 0} onChange={e => change({title: e.target.value})}/>
      </label>
      <label>{t("Message")} *
        <textarea required maxLength={500} rows={3} value={item.message} onChange={e => change({message: e.target.value})}/>
      </label>
      <div className="ps-settings-profile">
        <label>{t("Link text")}
          <input value={item.link_label} maxLength={60} required={!!item.link_url} onChange={e => change({link_label: e.target.value})}/>
        </label>
        <label>{t("Link URL")}
          <input value={item.link_url} dir="ltr" maxLength={2048} required={!!item.link_label} placeholder="/news"
            pattern="(?:/(?!/).*|https://.+)" onChange={e => change({link_url: e.target.value})}/>
        </label>
        <label>{t("Display")}
          <select value={item.placement} onChange={e => change({placement: e.target.value as Announcement["placement"]})}>
            <option value="bar">{t("Top bar")}</option>
            <option value="card">{t("Corner card")}</option>
            <option value="dialog">{t("Dialog")}</option>
            <option value="inline">{t("Inline in page")}</option>
          </select>
        </label>
        <label>{t("Delay (seconds)")}
          <input type="number" min={0} max={60} required value={item.delay_seconds}
            onChange={e => change({delay_seconds: Number(e.target.value)})}/>
        </label>
      </div>
      <div className="ps-announcement-preview" data-placement={item.placement}>
        <span className="ps-settings-note">{t("Preview")}</span>
        <div dir="auto" lang={item.locale || undefined}>
          {item.title && <strong>{item.title}</strong>}
          <span>{item.message || t("Message")}</span>
          {item.link_label && <b>{item.link_label}</b>}
        </div>
      </div>
      <div className="ps-settings-profile">
        <label>{t("Language")}
          <select value={item.locale} onChange={e => change({locale: e.target.value})}>
            <option value="">{t("All languages")}</option>
            {Array.from(new Set([...languages, item.locale])).filter(Boolean).map(tag =>
              <option key={tag} value={tag}>{languageName(tag)} ({tag})</option>)}
          </select>
        </label>
        <label>{t("Path")}
          <input dir="ltr" placeholder="/news" maxLength={2048} value={item.path} pattern="/(?!/)[^?#]*"
            onChange={e => change({path: e.target.value, descendants: !!e.target.value && item.descendants})}/>
        </label>
        <label>{t("Countries (ISO codes)")}
          <input dir="ltr" placeholder="US, DE" maxLength={256} value={countriesText}
            onChange={e => {
              const raw = e.target.value;
              setCountriesText(raw);
              change({countries: parseCountryCodes(raw)});
            }}
            onBlur={() => setCountriesText((parseCountryCodes(countriesText) ?? []).join(", "))}/>
        </label>
      </div>
      <p className="ps-settings-note">{t("Leave the path empty for all pages. Use / for the homepage.")}</p>
      <Switch label={t("Include subpages")} checked={item.descendants} disabled={!item.path || pending}
        onChange={descendants => change({descendants})}/>
      <div className="ps-settings-profile">
        {(() => {
          const zone = deskTimeZone();
          return (["starts_at", "ends_at"] as const).map(key => <label key={key}>{t(key === "starts_at" ? "From" : "To")} ({zone})
            <input type="datetime-local" step="1" value={formatDateTimeInput(item[key], zone, true)}
              min={key === "ends_at" ? (formatDateTimeInput(item.starts_at, zone, true) || undefined) : undefined} max="9999-12-31T23:59:59"
              onChange={e => {
                const text = e.target.value;
                if (!text) {
                  change(key === "ends_at" ? {ends_at: undefined, show_countdown: undefined} : {[key]: undefined});
                  return;
                }
                const instants = zonedScheduleInstants(text, zone);
                if (instants.length > 0) change({[key]: instants[0].toISOString()});
              }}/>
          </label>);
        })()}
      </div>
      <Switch label={t("Show countdown")} checked={Boolean(item.show_countdown && item.ends_at)} disabled={!item.ends_at || pending}
        onChange={show_countdown => change({show_countdown: show_countdown || undefined})}/>
      <div className="ps-actions">
        <Switch label={t("Publish")} checked={item.enabled} onChange={enabled => change({enabled})}/>
        <button type="button" className="rc-button" onClick={remove}>{t("Remove")}</button>
      </div>
      {item.id && <small className="ps-settings-note" dir="ltr">ID · {item.id}</small>}
    </fieldset>
  </PostBox>;
}

export function AnnouncementsScreen({session, onDirty, onBusy}: {
  session: Session; onDirty: (dirty: boolean) => void; onBusy: (busy: boolean) => void;
}) {
  const languages = session.site_languages?.locales ?? [];
  const t = useMessages(messages);
  const settings = useMessages(settingsMessages);
  const modules = useMessages(modulesMessages);
  const {locale} = useDeskLanguage();
  const labels = useAdminPatternLabels();
  const nextKey = useRef(-1);
  const [now, setNow] = useState(Date.now);
  useEffect(() => {
    const timer = window.setInterval(() => setNow(Date.now()), 15000);
    return () => window.clearInterval(timer);
  }, []);
  const form = useVersionedForm({request, toDraft, fingerprint, onDirty, onBusy, isConflict: isVersionConflict});
  const {draft, pending, outcome, latest} = form;
  const [liveStats, setLiveStats] = useState<Record<string, Counts> | undefined>();
  const [refreshingStats, setRefreshingStats] = useState(false);
  const statsAbort = useRef<AbortController | null>(null);
  useEffect(() => { setLiveStats(undefined); }, [form.saved]);
  useEffect(() => () => statsAbort.current?.abort(), []);
  const refreshStatistics = () => {
    statsAbort.current?.abort();
    const controller = new AbortController();
    statsAbort.current = controller;
    setRefreshingStats(true);
    void request("GET", undefined, undefined, controller.signal).then(fresh => {
      if (!controller.signal.aborted) setLiveStats(fresh.statistics);
    }, () => undefined).finally(() => {
      if (!controller.signal.aborted) setRefreshingStats(false);
    });
  };
  function edit(rows: Row[]) {
    form.clearOutcome();
    form.setDraft(rows);
  }
  function move(index: number, target: number) {
    if (!draft) return;
    const rows = draft.slice();
    rows.splice(target, 0, ...rows.splice(index, 1));
    edit(rows);
  }
  const maxAnnouncements = session.limits?.max_announcements ?? 64;
  return <main id="main" className="ps-main ps-settings-screen" lang={locale}>
    <ScreenHeader title={modules("Announcements")} action={{label: t("Add announcement"), disabled: !draft || pending || draft.length >= maxAnnouncements,
      onSelect: () => draft && edit([{key: nextKey.current--, item: empty}, ...draft])}}>
      {outcome?.saved && <Notice tone="success" dismissLabel={labels.dismiss} onDismiss={form.clearOutcome}>{settings("Settings saved.")}</Notice>}
      {outcome && !outcome.saved && <Notice tone="error">{settings("Could not save these settings.")} <span lang="en">{errorText(outcome.error)}</span></Notice>}
      {form.loadFailed && <Notice tone="error">{settings("Could not load these settings.")}
        <button type="button" className="rc-button" onClick={form.retry}>{settings("Retry")}</button>
      </Notice>}
      {form.conflict && <Notice tone="warning">
        <p>{settings("These settings changed elsewhere. Your edits are still here.")}</p>
        {!latest && <button type="button" className="rc-button" disabled={pending} onClick={() => void form.review()}>{settings("Review saved settings")}</button>}
      </Notice>}
    </ScreenHeader>
    {latest && <PostBox title={settings("Latest saved settings")} className="ps-settings-latest">
      <ol>{latest.items.map((item, i) => <li key={i}>{t(status(item, now))} · {item.title} {item.message} {item.link_url} {item.locale} {item.path}</li>)}</ol>
      <div className="ps-actions">
        <button type="button" className="rc-button" onClick={() => form.keepMine((rows, _, current) =>
          rows.map(row => row.item.id && !current.items.some(item => item.id === row.item.id)
            ? {...row, item: {...row.item, id: undefined}} : row))}>{settings("Keep my changes")}</button>
        <button type="button" className="rc-button" onClick={form.takeLatest}>{settings("Use saved settings")}</button>
      </div>
    </PostBox>}
    {!draft && !form.loadFailed && <p role="status">{settings("Loading settings…")}</p>}
    {draft && <form className="ps-announcements" onSubmit={e => {
      e.preventDefault();
      if (form.dirty) void form.save(rows => ({items: items(rows)}));
    }}>
      <p className="ps-screen-lead">{t("Visitors see the first active message that matches the page and language. Move messages up to give them priority.")}</p>
      {form.saved && <AnnouncementReport saved={form.saved} statistics={liveStats} session={session} disabled={pending || refreshingStats} onRefresh={refreshStatistics}/>}
      {!draft.length && <p>{t("No announcements yet.")}</p>}
      {draft.map((row, i) => <AnnouncementBox key={row.key} row={row} index={i} languages={languages} pending={pending} now={now}
        change={patch => edit(draft.map(r => r === row ? {...row, item: {...row.item, ...patch}} : r))}
        remove={() => edit(draft.filter(r => r !== row))}
        up={i ? () => move(i, i - 1) : undefined} down={i < draft.length - 1 ? () => move(i, i + 1) : undefined}/>)}
      <FormActions className="ps-announcement-actions">
        {form.saved?.items.some(item => item.id && !draft.some(row => row.item.id === item.id)) &&
          <span className="ps-settings-note">{t("Removing an announcement also deletes its statistics.")}</span>}
        <button type="submit" className="ps-primary btn btn-primary" disabled={pending || !form.dirty || form.conflict}>{settings("Save changes")}</button>
        {form.dirty && form.saved && <button type="button" className="rc-button" disabled={pending}
          onClick={() => form.saved && edit(toDraft(form.saved))}>{t("Cancel")}</button>}
      </FormActions>
    </form>}
  </main>;
}
