import {useEffect, useState} from "react";
import {FormActions, FormTable, FormTableRow, Notice, PostBox, ScreenHeader} from "@rcooler/react-admin";
import {api, APIError, errorText, writeJSON} from "../../api";
import type {ContentType, SiteLanguages, TypeSettings} from "../../api";
import {useDeskLanguage, useMessages} from "../../desk-language";
import {useAdminPatternLabels} from "../../desk/admin-pattern-labels";
import {deskHref} from "../../desk/router";
import {isReusableSectionType} from "../../sections";
import {readTypeSettings, saveTypeSettings} from "../types/types-api";
import type {TypeSettingsStatus} from "../types/types-api";
import {cleanPermalinkSettings, exampleLanguages, permalinkProblem, publicPathDisplay, validArchiveSlug} from "./permalinks";
import {permalinksMessages} from "./permalinks-messages";
import {TypePermalinkRows} from "./type-permalink-rows";

interface PermalinkBases {
  category_base: string;
  tag_base: string;
  search_base: string;
  feed_base: string;
  trailing_slash?: boolean;
  version: number;
}

type PermalinkBasesDraft = {
  category_base: string;
  tag_base: string;
  search_base: string;
  feed_base: string;
  trailing_slash: boolean;
};

const readPermalinkBases = (signal?: AbortSignal) => api<PermalinkBases>("/settings/permalinks", "GET", undefined, undefined, signal);
const savePermalinkBases = (expectedVersion: number, bases: PermalinkBasesDraft) =>
  api<PermalinkBases>("/settings/permalinks", "PUT", {expected_version: expectedVersion, ...bases});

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

export function PermalinksScreen({types, reloadTypes, onDirty, onBusy, languages, refreshSession}: {
  types: readonly ContentType[]; reloadTypes: () => void; onDirty: (dirty: boolean) => void; onBusy: (busy: boolean) => void;
  languages?: SiteLanguages; refreshSession?: () => Promise<void>;
}) {
  const t = useMessages(permalinksMessages);
  const {locale} = useDeskLanguage();
  const labels = useAdminPatternLabels();
  const listed = types.filter(type => !isReusableSectionType(type));
  const ids = listed.map(type => type.type_id).join(",");
  const [saved, setSaved] = useState<Record<string, TypeSettingsStatus>>({});
  const [drafts, setDrafts] = useState<Record<string, TypeSettings>>({});
  const [savedBases, setSavedBases] = useState<PermalinkBases>({category_base: "", tag_base: "", search_base: "", feed_base: "", trailing_slash: true, version: 0});
  const [draftBases, setDraftBases] = useState<PermalinkBasesDraft>({category_base: "", tag_base: "", search_base: "", feed_base: "", trailing_slash: true});
  const [basesProblem, setBasesProblem] = useState<string>("");
  const [loadFailed, setLoadFailed] = useState(false);
  const [attempt, setAttempt] = useState(0);
  const [saving, setSaving] = useState(false);
  const [problems, setProblems] = useState<Record<string, Problem>>({});
  const [done, setDone] = useState(false);

  useEffect(() => {
    const request = new AbortController();
    setLoadFailed(false);
    Promise.all([
      Promise.all(ids ? ids.split(",").map(id => readTypeSettings(id, request.signal)) : []),
      readPermalinkBases(request.signal),
    ]).then(([statuses, bases]) => {
      if (request.signal.aborted) return;
      const trailing = bases.trailing_slash ?? true;
      setSaved(Object.fromEntries(statuses.map(status => [status.type_id, status])));
      setDrafts(Object.fromEntries(statuses.map(status => [status.type_id, cleanPermalinkSettings(status.settings)])));
      setSavedBases({...bases, trailing_slash: trailing});
      setDraftBases({category_base: bases.category_base, tag_base: bases.tag_base, search_base: bases.search_base, feed_base: bases.feed_base, trailing_slash: trailing});
    }, () => { if (!request.signal.aborted) setLoadFailed(true); });
    return () => request.abort();
  }, [ids, attempt]);

  const savedTrailing = savedBases.trailing_slash ?? true;
  const changed = listed.filter(type => saved[type.type_id] && drafts[type.type_id] &&
    writeJSON(cleanPermalinkSettings(drafts[type.type_id])) !== writeJSON(cleanPermalinkSettings(saved[type.type_id].settings)));
  const basesChanged = draftBases.category_base !== savedBases.category_base ||
    draftBases.tag_base !== savedBases.tag_base ||
    draftBases.search_base !== savedBases.search_base ||
    draftBases.feed_base !== savedBases.feed_base ||
    draftBases.trailing_slash !== savedTrailing;
  const basesInvalid = [draftBases.category_base, draftBases.tag_base, draftBases.search_base, draftBases.feed_base]
    .some(value => value !== "" && !validArchiveSlug(value));
  const invalid = basesInvalid || listed.some(type => drafts[type.type_id] && permalinkProblem(drafts[type.type_id]));
  const loaded = listed.every(type => saved[type.type_id]);
  useEffect(() => { onDirty(changed.length > 0 || basesChanged); }, [changed.length, basesChanged, onDirty]);
  useEffect(() => () => onDirty(false), [onDirty]);
  useEffect(() => { onBusy(saving); return () => onBusy(false); }, [saving, onBusy]);

  const applyCleanDefaults = () => {
    setDraftBases(prev => ({
      ...prev,
      category_base: prev.category_base || "category",
      tag_base: prev.tag_base || "tag",
      search_base: prev.search_base || "search",
      feed_base: prev.feed_base || "feed",
    }));
    setDrafts(prev => {
      const next = {...prev};
      for (const type of listed) {
        const cur = next[type.type_id] ?? {};
        if (!cur.archive_disabled && !cur.archive_slug) {
          next[type.type_id] = {...cur, archive_slug: type.key === "post" ? "posts" : type.key};
        }
      }
      return next;
    });
  };

  // Types save one after another; a failure keeps that type's draft and the others' results.
  const save = async () => {
    if (saving || invalid || (!changed.length && !basesChanged)) return;
    setSaving(true); setDone(false); setProblems({}); setBasesProblem("");
    const next: Record<string, Problem> = {};
    const updated: Record<string, TypeSettingsStatus> = {};
    let savedAny = false;
    let failedAny = false;
    for (const type of changed) {
      const status = saved[type.type_id];
      try {
        updated[type.type_id] = await saveTypeSettings(type.type_id, status.version, withPermalinks(status.settings, drafts[type.type_id]));
        savedAny = true;
      } catch (error) {
        failedAny = true;
        next[type.type_id] = error instanceof APIError && error.status === 412 ? {kind: "stale"} : {kind: "failed", detail: errorText(error)};
      }
    }
    if (basesChanged) {
      try {
        const res = await savePermalinkBases(savedBases.version, draftBases);
        const trailing = res.trailing_slash ?? true;
        setSavedBases({...res, trailing_slash: trailing});
        setDraftBases({category_base: res.category_base, tag_base: res.tag_base, search_base: res.search_base, feed_base: res.feed_base, trailing_slash: trailing});
        savedAny = true;
        await refreshSession?.().catch(() => {});
      } catch (error) {
        failedAny = true;
        setBasesProblem(errorText(error));
      }
    }
    setSaved(previous => ({...previous, ...updated}));
    setDrafts(previous => ({...previous, ...Object.fromEntries(Object.entries(updated).map(([id, status]) => [id, cleanPermalinkSettings(status.settings)]))}));
    setProblems(next);
    setDone(savedAny && !failedAny);
    setSaving(false);
    if (Object.keys(updated).length) reloadTypes();
  };

  const effectiveLanguages: SiteLanguages = {
    default: languages?.default ?? "en",
    locales: languages?.locales ?? ["en"],
    codes: languages?.codes,
    trailing_slash: draftBases.trailing_slash,
  };
  const {main, other} = exampleLanguages(effectiveLanguages);
  const previewBase = (base: string, suffix: string, legacy: string) => {
    if (!base) return legacy;
    return [main, ...(other ? [other] : [])].map(loc => {
      const inside = loc === main ? `/${base}${suffix}` : `/${loc}/${base}${suffix}`;
      return publicPathDisplay(inside, effectiveLanguages);
    }).join(" · ");
  };
  const anyLegacy = !draftBases.category_base || !draftBases.tag_base || !draftBases.search_base || !draftBases.feed_base ||
    listed.some(type => !drafts[type.type_id]?.archive_disabled && !drafts[type.type_id]?.archive_slug);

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
      {basesProblem && <Notice tone="error">{t("Could not save site archive URL bases:")} <span lang="en">{basesProblem}</span></Notice>}
      {loadFailed && <Notice tone="error"><p>{t("Could not load these settings.")}</p>
        <button type="button" className="rc-button" onClick={() => setAttempt(value => value + 1)}>{t("Retry")}</button></Notice>}
    </ScreenHeader>
    <p className="ps-settings-lead">{t("Each content type suggests where its new articles are published and can list them on an archive page. Changing an archive slug redirects the old address; published articles keep their paths.")}</p>
    {loaded && anyLegacy && <Notice tone="info">
      <p>{t("Some archive, taxonomy, search, or feed URLs are currently using the fallback /_pressprout/ prefix. You can enable clean human-readable URLs below; legacy /_pressprout/ links automatically redirect with HTTP 308.")}</p>
      <button type="button" className="rc-button" disabled={saving} onClick={applyCleanDefaults}>{t("Fill clean URLs (recommended)")}</button>
    </Notice>}
    {!loaded && !loadFailed && <p role="status">{t("Loading settings…")}</p>}
    {loaded && <form onSubmit={event => { event.preventDefault(); void save(); }}>
      <h2 className="ps-settings-heading">{t("Content types")}</h2>
      {!listed.length && <p>{t("No content types yet.")}</p>}
      {listed.map(type => <PostBox key={type.type_id} className="ps-permalinks-type"
        title={typeName(type)}>
        <p className="ps-muted ps-permalinks-key"><bdi>{type.namespace}/{type.key}</bdi></p>
        <FormTable>
          <TypePermalinkRows type={type} draft={drafts[type.type_id] ?? {}} disabled={saving} languages={effectiveLanguages}
            onChange={changes => setDrafts(previous => ({...previous, [type.type_id]: {...previous[type.type_id], ...changes}}))}/>
        </FormTable>
        <p className="ps-permalinks-edit"><a href={deskHref(`types/${type.type_id}`)}>{t("Edit type")}</a></p>
      </PostBox>)}
      <PostBox title={t("Public URL format")}>
        {draftBases.trailing_slash !== savedTrailing && <Notice tone="warning">
          <p>{t("Changing the trailing slash setting updates every public URL on the site immediately. Old addresses keep working through permanent 308 redirects.")}</p>
        </Notice>}
        <FormTable>
          <FormTableRow label={t("Trailing slash")} group disabled={saving}
            description={t("Applies to pages, homepages, archives, taxonomies, and search. Files, feeds, media, and /_pressprout/ paths never get a trailing slash.")}>
            {() => <label className="ps-settings-check">
              <input type="checkbox" className="form-check-input" checked={draftBases.trailing_slash}
                onChange={e => setDraftBases(p => ({...p, trailing_slash: e.target.checked}))}/>
              <span>{t("Add a trailing slash to public URLs")}</span>
            </label>}
          </FormTableRow>
        </FormTable>
      </PostBox>
      <PostBox title={t("Taxonomy, search, and feed URLs")}>
        <p className="ps-muted">{t("Configure clean URL bases without /_pressprout/. Leave any field blank to keep the legacy /_pressprout/ path. Legacy links automatically 308-redirect to your clean bases.")}</p>
        <FormTable>
          <FormTableRow label={t("Category base")} description={<>{t("Active path:")} <code>{previewBase(draftBases.category_base, "/{slug}", "/_pressprout/terms/{locale}/category/{slug}")}</code></>}>
            {control => <div className="ps-settings-prefixed">
              <span className="ps-settings-prefix" aria-hidden="true">/</span>
              <input {...control} className="form-control ps-settings-slug" value={draftBases.category_base} disabled={saving} spellCheck={false} placeholder="category"
                onChange={e => setDraftBases(p => ({...p, category_base: e.target.value.trim()}))}/>
            </div>}
          </FormTableRow>
          <FormTableRow label={t("Tag base")} description={<>{t("Active path:")} <code>{previewBase(draftBases.tag_base, "/{slug}", "/_pressprout/terms/{locale}/tag/{slug}")}</code></>}>
            {control => <div className="ps-settings-prefixed">
              <span className="ps-settings-prefix" aria-hidden="true">/</span>
              <input {...control} className="form-control ps-settings-slug" value={draftBases.tag_base} disabled={saving} spellCheck={false} placeholder="tag"
                onChange={e => setDraftBases(p => ({...p, tag_base: e.target.value.trim()}))}/>
            </div>}
          </FormTableRow>
          <FormTableRow label={t("Search base")} description={<>{t("Active path:")} <code>{previewBase(draftBases.search_base, "", "/_pressprout/{locale}/search")}</code></>}>
            {control => <div className="ps-settings-prefixed">
              <span className="ps-settings-prefix" aria-hidden="true">/</span>
              <input {...control} className="form-control ps-settings-slug" value={draftBases.search_base} disabled={saving} spellCheck={false} placeholder="search"
                onChange={e => setDraftBases(p => ({...p, search_base: e.target.value.trim()}))}/>
            </div>}
          </FormTableRow>
          <FormTableRow label={t("Feed base")} description={<>{t("Active paths:")} <code>{previewBase(draftBases.feed_base, ".rss", "/_pressprout/{locale}/feed.rss")}</code></>}>
            {control => <div className="ps-settings-prefixed">
              <span className="ps-settings-prefix" aria-hidden="true">/</span>
              <input {...control} className="form-control ps-settings-slug" value={draftBases.feed_base} disabled={saving} spellCheck={false} placeholder="feed"
                onChange={e => setDraftBases(p => ({...p, feed_base: e.target.value.trim()}))}/>
            </div>}
          </FormTableRow>
        </FormTable>
      </PostBox>
      <FormActions>
        <button type="submit" className="ps-primary btn btn-primary" disabled={saving || (!changed.length && !basesChanged) || invalid}>{t("Save changes")}</button>
      </FormActions>
    </form>}
  </main>;
}

/** The name the desk menu gives the type: its plural label, else its registered label. */
const typeName = (type: ContentType) => type.settings?.plural_label || type.label;
