import {useEffect, useState} from "react";
import {FormActions, FormTable, FormTableRow, Notice, PostBox, ScreenHeader} from "@rcooler/react-admin";
import {APIError, errorText, writeJSON} from "../../api";
import type {ContentType, SiteLanguages, TypeSettings} from "../../api";
import {useDeskLanguage, useMessages} from "../../desk-language";
import {useAdminPatternLabels} from "../../desk/admin-pattern-labels";
import {deskHref} from "../../desk/router";
import {reusableSectionType} from "../../sections";
import {readTypeSettings, saveTypeSettings} from "../types/types-api";
import type {TypeSettingsStatus} from "../types/types-api";
import {cleanPermalinkSettings, permalinkProblem} from "./permalinks";
import {permalinksMessages} from "./permalinks-messages";
import {TypePermalinkRows} from "./type-permalink-rows";

// Settings › Permalinks: WordPress's permalink structure, per content type. Each type keeps its
// template, archive switch and archive slug in its settings document, so a save sends the whole
// document with its version and leaves the other settings as they are.

type Problem = {kind: "stale"} | {kind: "failed"; detail: string};

const permalinkKeys = ["path_template", "archive_disabled", "archive_slug"] as const;

/** The type's full settings with the permalink fields replaced by the draft's. */
export function withPermalinks(saved: TypeSettings, draft: TypeSettings): TypeSettings {
  const next: TypeSettings = {...saved};
  for (const key of permalinkKeys) delete next[key];
  return {...next, ...cleanPermalinkSettings(draft)};
}

export function PermalinksScreen({types, reloadTypes, onDirty, onBusy, languages}: {
  types: readonly ContentType[]; reloadTypes: () => void; onDirty: (dirty: boolean) => void; onBusy: (busy: boolean) => void;
  languages?: SiteLanguages;
}) {
  const t = useMessages(permalinksMessages);
  const {locale} = useDeskLanguage();
  const labels = useAdminPatternLabels();
  const listed = types.filter(type => type.key !== reusableSectionType);
  const ids = listed.map(type => type.type_id).join(",");
  const [saved, setSaved] = useState<Record<string, TypeSettingsStatus>>({});
  const [drafts, setDrafts] = useState<Record<string, TypeSettings>>({});
  const [loadFailed, setLoadFailed] = useState(false);
  const [attempt, setAttempt] = useState(0);
  const [saving, setSaving] = useState(false);
  const [problems, setProblems] = useState<Record<string, Problem>>({});
  const [done, setDone] = useState(false);

  useEffect(() => {
    const request = new AbortController();
    setLoadFailed(false);
    Promise.all(ids ? ids.split(",").map(id => readTypeSettings(id, request.signal)) : []).then(statuses => {
      if (request.signal.aborted) return;
      setSaved(Object.fromEntries(statuses.map(status => [status.type_id, status])));
      setDrafts(Object.fromEntries(statuses.map(status => [status.type_id, cleanPermalinkSettings(status.settings)])));
    }, () => { if (!request.signal.aborted) setLoadFailed(true); });
    return () => request.abort();
  }, [ids, attempt]);

  const changed = listed.filter(type => saved[type.type_id] && drafts[type.type_id] &&
    writeJSON(cleanPermalinkSettings(drafts[type.type_id])) !== writeJSON(cleanPermalinkSettings(saved[type.type_id].settings)));
  const invalid = listed.some(type => drafts[type.type_id] && permalinkProblem(drafts[type.type_id]));
  const loaded = listed.every(type => saved[type.type_id]);
  useEffect(() => { onDirty(changed.length > 0); }, [changed.length, onDirty]);
  useEffect(() => () => onDirty(false), [onDirty]);
  useEffect(() => { onBusy(saving); return () => onBusy(false); }, [saving, onBusy]);

  // Types save one after another; a failure keeps that type's draft and the others' results.
  const save = async () => {
    if (saving || invalid || !changed.length) return;
    setSaving(true); setDone(false); setProblems({});
    const next: Record<string, Problem> = {};
    const updated: Record<string, TypeSettingsStatus> = {};
    for (const type of changed) {
      const status = saved[type.type_id];
      try {
        updated[type.type_id] = await saveTypeSettings(type.type_id, status.version, withPermalinks(status.settings, drafts[type.type_id]));
      } catch (error) {
        next[type.type_id] = error instanceof APIError && error.status === 412 ? {kind: "stale"} : {kind: "failed", detail: errorText(error)};
      }
    }
    setSaved(previous => ({...previous, ...updated}));
    setDrafts(previous => ({...previous, ...Object.fromEntries(Object.entries(updated).map(([id, status]) => [id, cleanPermalinkSettings(status.settings)]))}));
    setProblems(next);
    setDone(Object.keys(updated).length > 0 && !Object.keys(next).length);
    setSaving(false);
    if (Object.keys(updated).length) reloadTypes();
  };

  return <main id="main" className="ps-main ps-settings-screen ps-permalinks" lang={locale}>
    <ScreenHeader title={t("Permalink settings")}>
      {done && <Notice tone="success" dismissLabel={labels.dismiss} onDismiss={() => setDone(false)}>{t("Settings saved.")}</Notice>}
      {listed.filter(type => problems[type.type_id]).map(type => {
        const problem = problems[type.type_id];
        return problem.kind === "stale"
          ? <Notice key={type.type_id} tone="warning"><p>{t("{type} changed elsewhere. Reload to see the saved settings.", {type: typeName(type)})}</p>
            <button type="button" className="rc-button" onClick={() => setAttempt(value => value + 1)}>{t("Reload")}</button></Notice>
          : <Notice key={type.type_id} tone="error">{t("Could not save {type}.", {type: typeName(type)})} <span lang="en">{problem.detail}</span></Notice>;
      })}
      {loadFailed && <Notice tone="error"><p>{t("Could not load these settings.")}</p>
        <button type="button" className="rc-button" onClick={() => setAttempt(value => value + 1)}>{t("Retry")}</button></Notice>}
    </ScreenHeader>
    <p className="ps-settings-lead">{t("Each content type suggests where its new articles are published and can list them on an archive page. Changing an archive slug redirects the old address; published articles keep their paths.")}</p>
    {!loaded && !loadFailed && <p role="status">{t("Loading settings…")}</p>}
    {loaded && <form onSubmit={event => { event.preventDefault(); void save(); }}>
      <h2 className="ps-settings-heading">{t("Content types")}</h2>
      {!listed.length && <p>{t("No content types yet.")}</p>}
      {listed.map(type => <PostBox key={type.type_id} className="ps-permalinks-type"
        title={typeName(type)}>
        <p className="ps-muted ps-permalinks-key"><bdi>{type.namespace}/{type.key}</bdi></p>
        <FormTable>
          <TypePermalinkRows type={type} draft={drafts[type.type_id] ?? {}} disabled={saving} languages={languages}
            onChange={changes => setDrafts(previous => ({...previous, [type.type_id]: {...previous[type.type_id], ...changes}}))}/>
        </FormTable>
        <p className="ps-permalinks-edit"><a href={deskHref(`types/${type.type_id}`)}>{t("Edit type")}</a></p>
      </PostBox>)}
      <h2 className="ps-settings-heading">{t("Fixed addresses")}</h2>
      <FormTable>
        <FormTableRow label={t("Category and tag archives")} description={t("These addresses are fixed by the server.")}>
          {() => <p className="ps-settings-fact"><code>/_pressprout/terms/{"{locale}"}/category/{"{slug}"}</code> · <code>/_pressprout/terms/{"{locale}"}/tag/{"{slug}"}</code></p>}
        </FormTableRow>
        <FormTableRow label={t("Search and feeds")}>
          {() => <p className="ps-settings-fact"><code>/_pressprout/{"{locale}"}/search</code> · <code>/_pressprout/{"{locale}"}/feed.rss</code> · <code>/_pressprout/{"{locale}"}/feed.atom</code></p>}
        </FormTableRow>
      </FormTable>
      <FormActions>
        <button type="submit" className="ps-primary btn btn-primary" disabled={saving || !changed.length || invalid}>{t("Save changes")}</button>
      </FormActions>
    </form>}
  </main>;
}

/** The name the desk menu gives the type: its plural label, else its registered label. */
const typeName = (type: ContentType) => type.settings?.plural_label || type.label;
