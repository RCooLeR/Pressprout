import {useEffect, useId, useMemo, useRef, useState} from "react";
import type {FormEvent, ReactNode} from "react";
import {useDeskLanguage, useMessages} from "./desk-language";
import {articleMessages} from "./article-messages";
import type {ArticleMessage} from "./article-messages";
import type {ArticleRemovalNotice} from "./workspace-messages";
import {api, APIError, errorText, parseJSON, writeJSON} from "./api";
import type {Article, ArticleLayout, ContentType, Session, TypeSchema} from "./api";
import {BlocksEditor, blockEditorProblem, emptyBody, newID, savedOpaqueBlocks} from "./blocks";
import type {BlockCanvasState} from "./blocks";
import {Scheduling} from "./scheduling";
import {Redirects} from "./redirects";
import type {RedirectChange} from "./redirects";
import {FieldsEditor, flexibleRowChoices} from "./fields";
import type {FlexibleRowChoice} from "./fields";
import {changesProtectedValues, fieldPermissions, fieldRoot, parseFieldValues} from "./field-permissions";
import {Translations} from "./translations";
import {History} from "./history";
import {Discussion} from "./discussion";
import {CategoryBox, TagBox} from "./taxonomy";
import {taxonomyMessages} from "./taxonomy-messages";
import {referenceID, useReferenceSummaries} from "./reference-picker";
import {ModuleOverrides, useModuleFields} from "./module-overrides";
import {PublicationEventLink} from "./publication-events";
import {ArticleDiagnostic} from "./diagnostics";
import {ArticleReviews} from "./editorial-review";
import {ArticlePromotionLink} from "./content-promotion";
import {ArticlePassword} from "./article-password";
import {ArticleModuleActions} from "./article-module-actions";
import {ArticleSyndication} from "./syndication";
import {ArticleQuality} from "./content-quality";
import {QualityPolicy} from "./quality-policy";
import {DraftRecovery, useDraftRecovery} from "./draft-recovery";
import {isFreshRecovery, recoveryAccount} from "./draft-recovery-store";
import type {RecoveryCopy} from "./draft-recovery-store";
import {RecoveryConflicts} from "./recovery-conflicts";
import type {RecoveryConflict} from "./recovery-conflicts";
import {mergeDraftEdits} from "./recovery-blocks";
import {ReferenceUsage} from "./reference-usage";
import {reusableSectionType, SectionApproval} from "./sections";
import {ClassicReviewPanel} from "./classic-review";
import {ACFBodyReviewPanel} from "./acf-body-review";
import {useSEOBox} from "./article-seo";
import {EditorialTools} from "./editorial-tools";
import {ThemeReleaseBrowser} from "./theme-release-browser";
import {themeMessages} from "./theme-messages";
import type {ApprovedArtwork} from "./external-editorial";
import {useAdminPatternLabels} from "./desk/admin-pattern-labels";
import {EditorScreenOptions, revealInBox, useEditorBoxes} from "./features/editor/editor-boxes";
import {preferencesAccount} from "./features/editor/editor-preferences";
import {isFirstInvalidControl} from "./field-tabs";
import {editorMessages} from "./features/editor/editor-messages";
import {editorMode} from "./features/editor/blocks/editor-mode";
import {EditorSidebar} from "./features/editor/blocks/editor-sidebar";
import {FeaturedImageBox} from "./features/editor/featured-image-box";
import {fieldGroupBoxID, fieldGroups} from "./features/editor/field-groups";
import type {FieldGroup} from "./features/editor/field-groups";
import {LocaleTabs} from "./features/editor/locale-tabs";
import {PublishBox} from "./features/editor/publish-box";
import {PostBoxColumn} from "./features/editor/ui/postbox-column";
import type {ColumnBox} from "./features/editor/ui/postbox-column";
import {suggestedArticlePath} from "./features/settings/permalinks";

interface PreviewLink {id: string; url: string; expires_at: string;}
interface PreviewTheme {id: string; version: string;}

function PreviewThemePicker({theme, change, disabled, canList}: {
  theme: PreviewTheme; change: (theme: PreviewTheme) => void; disabled: boolean; canList: boolean;
}) {
  const t = useMessages(articleMessages);
  const themeLabel = useMessages(themeMessages);
  const manual = <div className="ps-form-row">
    <label>{t("Theme ID")}<input value={theme.id} maxLength={98} disabled={disabled}
      onChange={event => change({...theme, id:event.target.value})}/></label>
    <label>{t("Theme version")}<input value={theme.version} maxLength={29} disabled={disabled}
      onChange={event => change({...theme, version:event.target.value})}/></label>
  </div>;
  if (!canList) return manual;
  return <>
    <ThemeReleaseBrowser disabled={disabled}
      selected={release => release.id === theme.id && release.version === theme.version}
      choose={({id, version}) => change({id, version})}/>
    <details>
      <summary>{themeLabel("Enter theme ID and version manually")}</summary>
      {manual}
    </details>
  </>;
}

function previewURL(value: string) {
  const url = new URL(value, window.location.href);
  if (url.protocol !== "https:" && url.protocol !== "http:") throw new Error("The preview server returned an invalid URL.");
  return url.href;
}

function FlexibleRowPreview({contentID, revision, rowID, canListThemes, dirty, locked}: {
  contentID?: string; revision?: number; rowID: string; canListThemes: boolean; dirty: boolean; locked: boolean;
}) {
  const t = useMessages(articleMessages);
  const {locale: deskLocale} = useDeskLanguage();
  const [themeSelection, setThemeSelection] = useState<PreviewTheme | null>(null);
  const [link, setLink] = useState<(PreviewLink & {revision: number; theme?: PreviewTheme})>();
  const [busy, setBusy] = useState(false);
  const [problem, setProblem] = useState("");
  const theme = themeSelection ? {id:themeSelection.id.trim(), version:themeSelection.version.trim()} : undefined;
  const endpoint = `/content/${contentID}/previews`;
  const canCreate = contentID && revision && !dirty && !locked && !busy && !link && (!theme || (theme.id && theme.version));
  const issue = async (button: HTMLButtonElement) => {
    if (!canCreate || !revision) return;
    // Integer and JSON editors can hold invalid input before the draft values change.
    const invalid = Array.from(button.form?.querySelectorAll<HTMLInputElement | HTMLTextAreaElement>("input:invalid, textarea:invalid") ?? [])
      .find(control => control.validity.customError);
    if (invalid) {
      invalid.reportValidity();
      return;
    }
    setBusy(true); setProblem("");
    try {
      const response = await api<PreviewLink>(endpoint, "POST", {revision, theme, flexible_row_id:rowID});
      setLink({...response, url:previewURL(response.url), revision, theme});
    } catch (error) { setProblem(errorText(error)); }
    finally { setBusy(false); }
  };
  const revoke = async () => {
    if (!link || busy) return;
    setBusy(true); setProblem("");
    try {
      await api(endpoint + "/" + encodeURIComponent(link.id), "DELETE");
      setLink(undefined);
    } catch (error) {
      if (error instanceof APIError && error.status === 404) setLink(undefined);
      else setProblem(errorText(error));
    } finally { setBusy(false); }
  };
  return <details>
    <summary>{t("Preview this row")}</summary>
    <p className="ps-muted">{t("The preview uses the saved draft revision and includes only row fields available to public themes.")}</p>
    {(!contentID || dirty) && <p className="ps-muted">{t("Save the draft to preview this row.")}</p>}
    <label><input type="checkbox" checked={!!themeSelection} disabled={locked || busy || !!link} onChange={event =>
      setThemeSelection(event.target.checked ? {id:"", version:""} : null)}/> {t("Preview an installed theme")}</label>
    {themeSelection && <PreviewThemePicker theme={themeSelection} change={setThemeSelection}
      disabled={locked || busy || !!link} canList={canListThemes}/>}
    {problem && <p className="ps-notice" role="alert">{t("Row preview request failed.")} <span lang="en">{problem}</span></p>}
    <div className="ps-actions">
      {!link && <button type="button" disabled={!canCreate} onClick={event => void issue(event.currentTarget)}>{t("Create row preview link")}</button>}
      {link && <>
        {!dirty && String(revision) === String(link.revision) &&
          <a href={link.url} target="_blank" rel="noreferrer">{t("Open row preview ↗")}</a>}
        <button type="button" disabled={busy} onClick={() => void revoke()}>{t("Revoke row preview link")}</button>
        <span className="ps-muted">{link.theme ? `${link.theme.id}@${link.theme.version}` : t("Current theme")}
          {" · "}{t("Draft revision")} {String(link.revision)}</span>
        <span className="ps-muted">{t("Expires {time}").replace("{time}", new Date(link.expires_at).toLocaleTimeString(deskLocale))}</span>
      </>}
    </div>
    {link && <p className="ps-muted">{t("Keep the link private. Anyone with the link can open the preview while it is valid.")}</p>}
  </details>;
}

type RecoveryBase = Pick<Article, "title" | "slug" | "body" | "values" | "term_ids" | "layout_key" | "featured_image_version_id" | "module_overrides">;

/** Whether a saved body has blocks, which a body-less type's next save removes. */
function hasBodyBlocks(body: unknown) {
  const blocks = typeof body === "object" && body !== null ? (body as {blocks?: unknown}).blocks : undefined;
  return Array.isArray(blocks) && blocks.length > 0;
}

function EnglishPanel({children}: {children: ReactNode}) {
  return <div lang="en" style={{display:"contents"}}>{children}</div>;
}

function authoredTitle(message: string, article: Article) {
  const [before, after] = message.split("{title}");
  return <>{before}<span lang={article.locale}>{article.title}</span>{after}</>;
}

function draftFromArticle(article: Article | null, preferredLocale: string) {
  return {
    title: article?.title ?? "",
    slug: article?.slug ?? "",
    locale: article?.locale ?? preferredLocale,
    body: article ? writeJSON(article.body, true) : emptyBody(),
    values: writeJSON(article?.values ?? [], true),
    termIDs: [...(article?.term_ids ?? [])].sort().join(","),
    layoutKey: article?.layout_key ?? "",
    featuredImage: article?.featured_image_version_id ?? "",
  };
}

export function ArticleEditor({initial, session, types, onSaved, onTrashed, onDirty, translationSource, translationLocale, initialTypeKey, onTranslate, onOpen, redirectPath, onFinishRedirect, openReview, openQuality, onBrowse, onNew}: {
  initial: Article | null; session: Session; types: ContentType[]; onSaved: (article: Article) => void; onDirty: (dirty: boolean) => void;
  onTrashed: (article: Article, message: ArticleRemovalNotice, eventID?: string) => void;
  translationSource: Article | null; onTranslate: (source: Article, locale?: string) => void; onOpen: (id: string) => void;
  /** The language a new translation starts in, when its tab named one. */
  translationLocale?: string;
  /** A new draft starts with the type of this key (from /admin/articles/new?type=), else the first type. */
  initialTypeKey?: string;
  redirectPath: string; onFinishRedirect: () => void; openReview: boolean; openQuality: boolean;
  onBrowse?: () => void; onNew?: () => void;
}) {
  const {locale: deskLocale} = useDeskLanguage();
  const t = useMessages(articleMessages);
  const preferredLocale = session.locale || (translationSource ? translationLocale ?? "" : "en");
  const [article, setArticle] = useState(initial);
  const [newFormID] = useState(newID);
  const [draft, setDraft] = useState(() => draftFromArticle(initial, preferredLocale));
  const [overrideEdits, setOverrideEdits] = useState<Record<string, string>>({});
  const defaultTypeID = (initialTypeKey ? types.find(type => type.key === initialTypeKey)?.type_id : undefined) ?? types[0]?.type_id ?? "";
  const [typeID, setTypeID] = useState(initial?.type_id ?? translationSource?.type_id ?? defaultTypeID);
  const [path, setPath] = useState(initial?.path ?? "");
  const [visibility, setVisibility] = useState(initial?.visibility ?? "public");
  const [conflict, setConflict] = useState<Article | null>(null);
  const [overlaps, setOverlaps] = useState<RecoveryConflict[]>([]);
  const [artworkReview, setArtworkReview] = useState<{artwork:ApprovedArtwork; attempt:number}>();
  const [lastArtwork, setLastArtwork] = useState<ApprovedArtwork>();
  const [busy, setBusy] = useState(false);
  const [stagingProposal, setStagingProposal] = useState(false);
  const [pendingBodySource, setPendingBodySource] = useState(false);
  const [message, setMessage] = useState<{text: ArticleMessage; eventID?: string; revision?: string}>();
  const [problem, setProblem] = useState<{detail: string; prefix?: ArticleMessage; suffix?: ArticleMessage}>();
  const reportProblem = (detail: string, prefix?: ArticleMessage, suffix?: ArticleMessage) => setProblem({detail, prefix, suffix});
  const [preview, setPreview] = useState<(PreviewLink & {revision: number; theme?: PreviewTheme}) | null>(null);
  const [previewTheme, setPreviewTheme] = useState<PreviewTheme | null>(null);
  const [previewProblem, setPreviewProblem] = useState("");
  const [recoveredSource, setRecoveredSource] = useState<Article>();
  const [layouts, setLayouts] = useState<ArticleLayout[] | null>();
  const [layoutAttempt, setLayoutAttempt] = useState(0);
  useEffect(() => {
    const request = new AbortController();
    api<{layouts?: unknown}>("/layouts", "GET", undefined, undefined, AbortSignal.any([request.signal, AbortSignal.timeout(10_000)])).then(result => {
      const entries = result?.layouts;
      if (!Array.isArray(entries) || !entries.every(layout => typeof layout?.key === "string" && typeof layout.label === "string")) {
        throw new Error("Invalid article layout catalog.");
      }
      if (!request.signal.aborted) setLayouts(entries);
    }).catch(() => {
      if (!request.signal.aborted) setLayouts(null);
    });
    return () => request.abort();
  }, [layoutAttempt]);
  const baseline = useMemo(() => draftFromArticle(article, preferredLocale), [article, preferredLocale]);
  const savedOpaque = useMemo(() => savedOpaqueBlocks(article?.body), [article?.body]);
  const selectedTypeID = typeID || defaultTypeID;
  const schemaScope = JSON.stringify([selectedTypeID, session.role, session.locale, session.content_id]);
  const [schemaState, setSchemaState] = useState<{scope: string; schema?: TypeSchema; error?: string}>();
  useEffect(() => {
    if (!selectedTypeID) return;
    const request = new AbortController();
    api<TypeSchema>(`/types/${selectedTypeID}`, "GET", undefined, undefined, request.signal).then(schema => {
      if (!request.signal.aborted) setSchemaState({scope:schemaScope, schema});
    }, error => {
      if (!request.signal.aborted) setSchemaState({scope:schemaScope, error:errorText(error)});
    });
    return () => request.abort();
  }, [selectedTypeID, schemaScope]);
  const schema = schemaState?.scope === schemaScope ? schemaState.schema : undefined;
  const schemaError = schemaState?.scope === schemaScope ? schemaState.error : undefined;
  const fieldAccess = useMemo(() => fieldPermissions(schema, session.role), [schema, session.role]);
  const fieldsAnchor = useId();
  const titleID = useId();
  const fieldRows = useMemo(() => {
    const {fields, restricted, restrictedStructure} = fieldAccess;
    const flexible = fields.some(field => (field.parent_id ?? fieldRoot) === fieldRoot &&
      field.kind === "container" && field.one_layout && field.public && !restricted.has(field.id) && !restrictedStructure.has(field.id) &&
      fields.some(layout => layout.parent_id === field.id && layout.kind === "container" && layout.public && !restricted.has(layout.id)));
    if (!flexible) return;
    return flexibleRowChoices(fields,parseFieldValues(draft.values) ?? [],restricted,restrictedStructure);
  },[fieldAccess,draft.values]);
  const fieldGroupsRef = useRef<FieldGroup[]>([]);
  function focusFields(row?: FlexibleRowChoice) {
    // Open the field group's box first: a collapsed box keeps its fields hidden.
    const group = fieldGroupsRef.current.find(candidate => !row || candidate.fields.some(field => field.id === row.fieldID)) ?? fieldGroupsRef.current[0];
    if (group && boxes.isCollapsed(fieldGroupBoxID(group))) {
      boxes.expand(fieldGroupBoxID(group));
      requestAnimationFrame(() => focusFields(row));
      return;
    }
    const heading = document.getElementById(fieldsAnchor);
    const target = row && document.getElementById(`${fieldsAnchor}-${row.fieldID}-${row.rowID}`);
    const hiddenPanel = target && target.closest('[role="tabpanel"][hidden]');
    if (hiddenPanel) {
      const tab = document.getElementById(hiddenPanel.getAttribute("aria-labelledby") ?? "");
      if (tab instanceof HTMLButtonElement) tab.click();
      requestAnimationFrame(() => (target?.closest('[role="tabpanel"][hidden]') ? heading : target)?.focus());
    } else (target || heading)?.focus();
  }
  const rawFieldsReadOnly = session.role !== "admin" &&
    (!schema || fieldAccess.restricted.size > 0 || fieldAccess.restrictedStructure.size > 0);
  const draftEdits = useMemo(() => {
    const edits: Partial<typeof draft> = {};
    for (const key of Object.keys(draft) as (keyof typeof draft)[]) if (draft[key] !== baseline[key]) edits[key] = draft[key];
    return edits;
  }, [draft, baseline]);
  const dirty = Object.keys(overrideEdits).length > 0 || Object.keys(draftEdits).length > 0 ||
    (!article && !translationSource && selectedTypeID !== defaultTypeID);
  useEffect(() => {
    setPreview(null);
    setPreviewProblem("");
  }, [article?.content_id, article?.draft_revision, dirty]);
  const unsaved = dirty || pendingBodySource || (article != null && (path !== (article.path ?? "") || visibility !== (article.visibility ?? "public")));
  const canRedirect = session.can_publish && article?.visibility === "public" && !!article.published_revision;
  useEffect(() => onDirty(unsaved || (canRedirect && !!redirectPath)), [unsaved, canRedirect, redirectPath, onDirty]);
  const source = recoveredSource ?? translationSource;
  const recoveryBase = article ?? source;
  const recoveryVersion = String(recoveryBase?.version ?? "");
  const account = session.can_edit ? recoveryAccount(session) : "";
  const artworkKey = article && account && session.can_operate && session.ai_image_generation ?
    `pressprout:approved-artwork:${JSON.stringify([account, session.role, session.locale, session.content_id, article.content_id])}` : "";
  useEffect(() => {
    setLastArtwork(undefined);
    setArtworkReview(undefined);
    if (!artworkKey) return;
    try {
      const saved = JSON.parse(sessionStorage.getItem(artworkKey) ?? "null") as Partial<ApprovedArtwork> | null;
      if (saved && typeof saved.id === "string" && /^[a-f0-9]{8}(?:-[a-f0-9]{4}){3}-[a-f0-9]{12}$/i.test(saved.id) &&
          (saved.placement === "featured" || saved.placement === "inline")) {
        setLastArtwork({id:saved.id, placement:saved.placement});
      }
    } catch { /* The approved job is still available in recent image requests. */ }
  }, [artworkKey]);
  const openArtwork = (artwork: ApprovedArtwork) => {
    if (!artworkKey) return;
    // Keep only the request ID and placement, independently of manual jobs.
    try { sessionStorage.setItem(artworkKey, JSON.stringify(artwork)); }
    catch { /* The current tab can still review the job in memory. */ }
    setLastArtwork(artwork);
    setArtworkReview(previous => ({artwork, attempt:(previous?.attempt ?? 0)+1}));
  };
  const scope = article ? `article:${article.content_id}` : source ? `translation:${source.content_id}` : !session.content_id ? "new" : "";
  const recoverySnapshot = useMemo(() => dirty ? {version: recoveryVersion, revision: String(recoveryBase?.draft_revision ?? ""),
    locale: draft.locale, typeID: selectedTypeID, edits: draftEdits, overrides: overrideEdits} : undefined,
  [dirty, recoveryVersion, recoveryBase?.draft_revision, draft.locale, selectedTypeID, draftEdits, overrideEdits]);
  const recovery = useDraftRecovery(account, scope, recoverySnapshot);
  const moduleFields = useModuleFields(session.can_edit ? selectedTypeID : "");
  const [pendingRecovery, setPendingRecovery] = useState<{copy: RecoveryCopy; version: string; revision: string; conflicts: RecoveryConflict[]}>();
  const locked = busy || !!conflict || !!pendingRecovery;
  const saveBlocked = locked || stagingProposal || pendingBodySource;
  const publishBlocked = saveBlocked || dirty;
  const referenceScope = JSON.stringify([selectedTypeID, article?.content_id, translationSource?.content_id,
    session.username, session.role, session.locale, session.content_id]);
  const featuredID = referenceID(draft.featuredImage);
  const featured = useReferenceSummaries("media", referenceScope, [featuredID]);
  const featuredSummary = featured.lookup(featuredID);
  const set = (key: keyof typeof draft, value: string) => setDraft(previous => ({...previous, [key]: value}));
  const accept = (updated: Article, reload: boolean, preservePublication = false) => {
    setArticle(updated);
    if (reload) {
      setPendingBodySource(false);
      setDraft(draftFromArticle(updated, preferredLocale));
      setOverrideEdits({});
    }
    if (!preservePublication || path === (article?.path ?? "")) setPath(updated.path ?? "");
    if (!preservePublication || visibility === (article?.visibility ?? "public")) setVisibility(updated.visibility ?? "public");
    onSaved(updated);
  };
  const refreshConflict = async () => {
    if (!article) return;
    const latest = await api<Article>(`/content/${article.content_id}`);
    if (String(latest.version) !== String(article.version)) setConflict(latest);
  };
  const recoverDraft = async (candidate: RecoveryCopy, selected?: {version: string; serverFields: Set<string>}) => {
    if (!account || !scope || !isFreshRecovery(candidate) || unsaved || busy || conflict || (pendingRecovery && !selected)) return;
    setBusy(true); setProblem(undefined);
    try {
      const current = await api<Session>("/session");
      if (!current.can_edit || recoveryAccount(current) !== account || (current.content_id && !recoveryBase)) {
        throw new Error("This account cannot recover edits for this article.");
      }
      const latest = recoveryBase ? await api<Article>(`/content/${recoveryBase.content_id}`) : undefined;
      const copy = await recovery.currentCopy(candidate.id);
      if (!copy) throw new Error("This recovery copy is no longer available.");
      if (current.locale && current.locale !== copy.locale) throw new Error("This account cannot recover edits for this locale.");
      if ((latest && latest.type_id !== copy.typeID) || (!latest && !types.some(candidate => candidate.type_id === copy.typeID))) {
        throw new Error("The content type for this recovery copy is unavailable.");
      }
      const changed = copy.version !== String(latest?.version ?? "");
      const base = draftFromArticle(article ? latest ?? article : null, preferredLocale);
      let edits = copy.edits, overrides = copy.overrides;
      if (article && latest && changed && copy.revision !== String(latest.draft_revision)) {
        const prior = await api<RecoveryBase>(`/content/${latest.content_id}/revisions/${copy.revision}`);
        const original = draftFromArticle({...latest, ...prior, layout_key:prior.layout_key, term_ids:prior.term_ids,
          featured_image_version_id:prior.featured_image_version_id}, preferredLocale);
        // Choices apply only to the server version and local copy displayed.
        const choices = selected?.version === String(latest.version) && copy.saved === candidate.saved ? selected.serverFields : undefined;
        const merged = mergeDraftEdits(original, base, edits, prior.module_overrides, latest.module_overrides, overrides, choices);
        const {conflicts} = merged;
        if (conflicts.length && !choices) {
          setPendingRecovery({copy, version:String(latest.version), revision:String(latest.draft_revision), conflicts});
          return;
        }
        edits = merged.edits;
        overrides = merged.overrides;
      }
      if (edits.values !== undefined && current.role !== "admin") {
        const currentSchema = await api<TypeSchema>(`/types/${copy.typeID}`);
        if (changesProtectedValues(base.values, edits.values, fieldPermissions(currentSchema, current.role))) {
          reportProblem("The recovered edits change fields restricted to other roles.");
          return;
        }
      }
      setPendingRecovery(undefined);
      if (latest && article) accept(latest, false);
      if (latest && source) setRecoveredSource(latest);
      setDraft({...base, ...edits});
      if (!article) setTypeID(copy.typeID);
      setOverrideEdits(Object.fromEntries(Object.entries(overrides)
        .filter(([id, value]) => value !== String(latest && article ? latest.module_overrides?.[id] ?? "" : ""))));
      const retained = Object.entries(edits).some(([key, value]) => base[key as keyof typeof base] !== value) ||
        Object.entries(overrides).some(([key, value]) => value !== String(latest && article ? latest.module_overrides?.[key] ?? "" : "")) ||
        (!article && !source && copy.typeID !== defaultTypeID);
      if (retained) recovery.markRecovered(copy);
      else recovery.discard(copy.id);
      setMessage({text: changed ? "Edits recovered. The server version changed. Review your edits before saving." : "Edits recovered. Review them before saving."});
    } catch (error) { reportProblem(errorText(error)); }
    finally { setBusy(false); }
  };
  const keepEdits = (latest: Article, choices?: Set<string>) => {
    const rebased = draftFromArticle(latest, preferredLocale);
    const merged = mergeDraftEdits(baseline, rebased, draftEdits, article?.module_overrides, latest.module_overrides, overrideEdits, choices);
    if (merged.conflicts.length && !choices) {
      setOverlaps(merged.conflicts);
      return;
    }
    if (merged.edits.values !== undefined && changesProtectedValues(rebased.values, merged.edits.values, fieldAccess)) {
      reportProblem("The recovered edits change fields restricted to other roles.");
      return;
    }
    if (path === (article?.path ?? "")) setPath(latest.path ?? "");
    if (visibility === (article?.visibility ?? "public")) setVisibility(latest.visibility ?? "public");
    setDraft({...rebased, ...merged.edits}); setArticle(latest); onSaved(latest);
    setOverrideEdits(merged.overrides); setOverlaps([]);
    setConflict(null); setProblem(undefined); setMessage({text: "Current version loaded. Review your edits before saving again."});
  };
  const perform = async (request: () => Promise<Article>, success: ArticleMessage, reload: boolean, preservePublication = reload, revision?: string) => {
    setBusy(true); setProblem(undefined); setMessage(undefined);
    try {
      const updated = await request();
      if (reload) recovery.clearSaved();
      accept(updated, reload, preservePublication);
      setMessage({text: success, eventID: updated.publication_event_id, revision});
      return true;
    } catch (error) {
      reportProblem(errorText(error));
      if (error instanceof APIError && error.status === 412 && article) {
        try {
          await refreshConflict();
        } catch (refreshError) {
          reportProblem(errorText(refreshError), "Could not load the current revision.", "Your edits are still in the editor.");
        }
      }
      return false;
    } finally { setBusy(false); }
  };
  const changeRedirect = (redirect: RedirectChange) => {
    if (!article) return Promise.resolve(false);
    const body = {path:redirect.path, expected_version:article.version};
    const request = async () => {
      const updated = await api<{version: number}>(`/content/${article.content_id}/redirects`, redirect.method,
        redirect.method === "PUT" ? {...body, status:redirect.status} : body);
      return {...article, version:updated.version, publication_event_id: undefined};
    };
    const message = redirect.method === "DELETE" ? "Redirect removed." : redirect.editing ? "Redirect updated." : "Redirect added.";
    return perform(request, message, false, true);
  };
  const save = (event: FormEvent) => {
    event.preventDefault();
    if (saveBlocked) return;
    let body: unknown;
    let values: unknown;
    if (!sideFieldsValid()) return;
    const bodylessType = !!type?.settings?.supports && !type.settings.supports.includes("editor") && type.key !== reusableSectionType;
    try { body = parseJSON(bodylessType ? emptyBody() : draft.body); values = parseJSON(draft.values); }
    catch (error) { reportProblem(errorText(error), "Check the article JSON."); return; }
    const bodyProblem = blockEditorProblem(body, savedOpaque);
    if (bodyProblem) {reportProblem(bodyProblem); return;}
    if (!Array.isArray(values)) { reportProblem("Custom field values must be an array."); return; }
    if (changesProtectedValues(baseline.values, draft.values, fieldAccess)) {
      reportProblem("Your edits change fields restricted to other roles.");
      return;
    }
    const moduleOverrides = Object.fromEntries((moduleFields.items ?? [])
      .filter(({id}) => Object.hasOwn(overrideEdits, id))
      .map(({id}) => [id, overrideEdits[id] === "" ? null : Number(overrideEdits[id])]));
    const changes = {title: draft.title, slug: draft.slug, body, values, term_ids: draft.termIDs ? draft.termIDs.split(",") : [],
      module_overrides: Object.keys(moduleOverrides).length ? moduleOverrides : undefined,
      featured_image_version_id: draft.featuredImage !== baseline.featuredImage ? draft.featuredImage || null : undefined};
    if (article) {
      const layoutKey = draft.layoutKey !== baseline.layoutKey ? draft.layoutKey : undefined;
      void perform(() => api(`/content/${article.content_id}`, "PUT", {...changes, layout_key: layoutKey}, article.version), "Draft saved.", true);
    } else if (source) {
      void perform(() => api(`/content/${source.content_id}/translations`, "POST",
        {...changes, locale:draft.locale, source_revision:source.draft_revision}, source.version),
        "Translation draft created.", true);
    } else {
      void perform(() => api("/content", "POST", {...changes, type_id: selectedTypeID, locale: draft.locale, layout_key: draft.layoutKey}), "Draft created.", true);
    }
  };
  /** Field groups in the sidebar sit outside the draft form: check their controls before saving. */
  const sideFieldsValid = () => {
    const controls = document.querySelectorAll<HTMLInputElement | HTMLSelectElement | HTMLTextAreaElement>(
      ".ps-document-sidebar .ps-fields-box input, .ps-document-sidebar .ps-fields-box select, .ps-document-sidebar .ps-fields-box textarea");
    const invalid = Array.from(controls).find(control => !control.validity.valid);
    if (!invalid) return true;
    revealInvalidField(invalid);
    return false;
  };
  /** A required field in a collapsed field group box: open the box, then show the browser's message. */
  const revealInvalidField = (target: EventTarget | null): boolean => {
    if (!(target instanceof HTMLInputElement || target instanceof HTMLSelectElement || target instanceof HTMLTextAreaElement)) return false;
    // The box itself (a postbox, or a seamless group's section), not its body ("field-group-<key>-body").
    const box = target.closest<HTMLElement>("section[id^='field-group-']");
    const group = box && fieldGroupsRef.current.find(candidate => `field-group-${candidate.key}` === box.id);
    if (!box || !group || (target.form && !isFirstInvalidControl(target))) return false;
    const collapsed = boxes.isCollapsed(fieldGroupBoxID(group));
    if (!collapsed && target.form) return false;
    if (collapsed) boxes.expand(fieldGroupBoxID(group));
    requestAnimationFrame(() => { target.focus(); target.reportValidity(); });
    return true;
  };
  const publish = (event: FormEvent) => {
    event.preventDefault();
    if (!article || publishBlocked) return;
    void perform(() => api(`/content/${article.content_id}/publication`, "POST", {revision: article.draft_revision, path, visibility}, article.version), "Publication updated.", false);
  };
  const withdraw = () => {
    if (!article || !window.confirm(t("Withdraw the current publication? Its draft history will remain available."))) return;
    void perform(() => api(`/content/${article.content_id}/publication`, "DELETE", undefined, article.version), "Publication withdrawn.", false);
  };
  const changePublicationPassword = (password: string | undefined, saved: () => void, signal: AbortSignal) => {
    if (!article || locked) return;
    const endpoint = `/content/${article.content_id}`;
    const removing = password === undefined;
    void perform(async () => {
      const request = api(`${endpoint}/publication/password`, removing ? "DELETE" : "PUT",
        removing ? undefined : {password}, article.version, signal);
      password = undefined;
      await request;
      saved();
      const latest = await api<Article>(endpoint, "GET", undefined, undefined, signal);
      if (String(latest.draft_revision) !== String(article.draft_revision)) {
        throw new APIError(412, "The password was updated and the draft changed. Review the current draft before saving again.");
      }
      return latest;
    }, removing ? "Publication password removed." : "Publication password saved.", false, true);
  };
  const moveToTrash = async () => {
    if (!article || !session.can_publish || locked || unsaved ||
      !window.confirm(t("Move “{title}” to Trash? This withdraws any publication and cancels scheduled publication. You can restore it as a draft.")
        .replace("{title}", () => article.title || t("Untitled article")))) return;
    setBusy(true); setProblem(undefined); setMessage(undefined);
    try {
      const updated = await api<Article>(`/content/${article.content_id}/trash`, "PUT", undefined, article.version);
      onTrashed(updated, "Article moved to Trash.", updated.publication_event_id);
    } catch (error) {
      reportProblem(errorText(error));
      if (error instanceof APIError && error.status === 412) {
        try { await refreshConflict(); }
        catch (refreshError) {
          if (refreshError instanceof APIError && refreshError.status === 404) {
            onTrashed(article, "This article is no longer available in Articles.");
          } else reportProblem(errorText(refreshError), "Could not load the current revision.");
        }
      }
    } finally { setBusy(false); }
  };
  const createPreview = async () => {
    const theme = previewTheme ? {id:previewTheme.id.trim(), version:previewTheme.version.trim()} : undefined;
    if (!article || locked || dirty || pendingBodySource || (theme && (!theme.id || !theme.version))) return;
    setBusy(true); setProblem(undefined); setMessage(undefined);
    setPreview(null); setPreviewProblem("");
    try {
      const link = await api<PreviewLink>(`/content/${article.content_id}/previews`, "POST", {revision:article.draft_revision, theme});
      setPreview({...link, url:previewURL(link.url), revision:article.draft_revision, theme});
    } catch (error) { setPreviewProblem(errorText(error)); }
    finally { setBusy(false); }
  };
  const changePreviewTheme = (theme: PreviewTheme | null) => {
    setPreviewTheme(theme);
    setPreview(null);
    setPreviewProblem("");
  };
  const type = types.find(item => item.type_id === (article?.type_id ?? selectedTypeID));
  const reusableSection = type?.key === reusableSectionType;
  const bodyTools = !(type?.settings?.supports && !type.settings.supports.includes("editor"));
  const compose = !article && !source && !reusableSection && bodyTools && session.can_edit && session.ai_composition && selectedTypeID;
  const shareArticle = article && !reusableSection && account && session.external_editorial;
  const suggestText = article && bodyTools && session.can_edit && session.ai_assistance;
  const insertText = article && !reusableSection && bodyTools && session.can_edit && session.ai_insertions;
  const findImage = article && !reusableSection && bodyTools && session.can_edit && session.ai_media_suggestions;
  const generateImage = article && !reusableSection && bodyTools && session.can_operate && session.can_edit && session.ai_image_generation;
  const layoutName = (key = "") => key
    ? layouts?.find(layout => layout.key === key)?.label ?? (layouts ? t("{key} (unavailable)").replace("{key}", () => key) : key)
    : t("Theme default");
  const problemDetail = (detail: string) => Object.hasOwn(articleMessages, detail)
    ? t(detail as ArticleMessage) : <span lang="en">{detail}</span>;
  const showFields = !!schema && (fieldAccess.fields.length > 0 || fieldAccess.restricted.size > 0 || fieldAccess.restrictedStructure.size > 0);
  const groups = showFields ? fieldGroups(fieldAccess.fields, schema?.definition.groups) : [];
  fieldGroupsRef.current = groups;
  // The account's box layout for this type; field groups marked collapsed start closed.
  const boxes = useEditorBoxes(preferencesAccount(session), type?.type_id ?? selectedTypeID,
    groups.filter(group => group.collapsed && !group.seamless).map(fieldGroupBoxID));
  // The block canvas reports whether it shows and its selected block; the sidebar then has
  // Article and Block tabs, and the canvas renders the block settings into the Block panel.
  const [canvas, setCanvas] = useState<BlockCanvasState>({active: false, selected: ""});
  const [inspectorHost, setInspectorHost] = useState<HTMLDivElement | null>(null);
  const [revealBlock, setRevealBlock] = useState(0);
  // A type's settings may switch boxes off (absent: every box). Without "editor" the body editor
  // is hidden and the article saves an empty body.
  const supports = type?.settings?.supports;
  const supported = (box: "editor" | "featured_image" | "categories" | "tags" | "seo" | "discussion") => !supports || supports.includes(box);
  const bodyless = !supported("editor") && !reusableSection;
  const labels = useAdminPatternLabels();
  const e = useMessages(editorMessages);
  const tx = useMessages(taxonomyMessages);
  const seo = useSEOBox({draft, articleID:article?.content_id, path:article?.path, origin:session.public_origin,
    disabled:!session.can_edit || locked, focusEditable:session.can_edit && !locked, sectionOnly:reusableSection,
    onChange:body => set("body",body), onReveal:() => boxes.expand("seo")});
  // A 404 report opens the redirect form in Article tools; a review or a finding opens the workflow box.
  useEffect(() => { if (redirectPath) boxes.expand("tools"); }, [redirectPath]);
  useEffect(() => { if (openReview || openQuality) boxes.expand("workflow"); }, [openReview, openQuality]);
  const unlistedLayout = draft.layoutKey && !layouts?.some(layout => layout.key === draft.layoutKey);
  const bodylessNotice = <div className="ps-bodyless-note" role="note">
    <p className="ps-muted">{e("This content type has no body text. Use the title and its fields.")}</p>
    {article && hasBodyBlocks(article.body) &&
      <p className="ps-notice">{e("This article still has body text from before. Saving it removes the body; earlier revisions keep it.")}</p>}
  </div>;
  const editableAcrossLocales = session.can_edit && !session.locale && (!session.content_id || session.content_id === "00000000-0000-0000-0000-000000000000");
  const documentBox: ColumnBox = {id:"document", title:t("Document settings"), className:"ps-document-settings", render:() => <>
    {!article && <div className="ps-form-row">
      <label>{t("Content type")}<select form="article-draft-form" aria-label={t("Content type")} required value={selectedTypeID} onChange={event => {
        moduleFields.retry();
        setTypeID(event.target.value);
        setOverrideEdits({});
      }} disabled={!session.can_edit || locked || !!translationSource}>
        <option value="" disabled>{t("Select a type")}</option>{types.map(type => <option value={type.type_id} key={type.type_id}>{type.label}</option>)}
      </select></label>
    </div>}
    {(article || !translationSource) && <>
      <label>{t("Article layout")}<select form="article-draft-form" aria-label={t("Article layout")} value={draft.layoutKey} onChange={event => set("layoutKey", event.target.value)}
        disabled={!session.can_edit || locked || !layouts}>
        <option value="">{t("Theme default")}</option>
        {unlistedLayout && <option value={draft.layoutKey} disabled>{layoutName(draft.layoutKey)}</option>}
        {layouts?.map(layout => <option key={layout.key} value={layout.key}>{layout.label}</option>)}
      </select></label>
      {unlistedLayout && layouts && <p className="ps-muted">{t("The active theme uses its default while this layout is unavailable.")}</p>}
      {layouts === null && <div className="ps-actions">
        <p className="ps-muted" role="status">{t("Could not load article layouts. You can still save your other edits.")}</p>
        <button type="button" disabled={locked} onClick={() => {setLayouts(undefined); setLayoutAttempt(attempt => attempt + 1);}}>{t("Retry layouts")}</button>
      </div>}
      {layouts === undefined && <p className="ps-muted" role="status">{t("Loading article layouts…")}</p>}
    </>}
  </>};
  const languageBox: ColumnBox = {id:"language", title:t("Language"), className:"ps-language-box", render:() => <>
    {!article ? <label>{t("Locale")}<input form="article-draft-form" required value={draft.locale} onChange={event => {
      const locale = event.target.value;
      setDraft(previous => ({...previous, locale, termIDs: ""}));
    }} disabled={!session.can_edit || locked || !!session.locale} maxLength={35} /></label> : <p lang={article.locale}>{article.locale}</p>}
    {article && <EnglishPanel><Translations article={article} editableAcrossLocales={editableAcrossLocales}
      disabled={saveBlocked || dirty} open={onOpen} create={()=>onTranslate(article)} adopted={updated=>{accept(updated,true);setMessage({text: "Shared edition adopted in this draft."});}}/></EnglishPanel>}
  </>};
  const termsDisabled = !session.can_edit || locked;
  const fieldBoxes: (ColumnBox & {position: FieldGroup["position"]})[] = groups.map((group, index) => ({id:fieldGroupBoxID(group),
    title:group.title ?? t("Custom fields"), position:group.position, anchor:`field-group-${group.key}`, seamless:group.seamless,
    className:`ps-fields-box${group.labelsLeft ? " ps-fields-labels-left" : ""}`,
    render:() => <FieldsEditor referenceScope={referenceScope} locale={draft.locale} focusAnchor={index === 0 ? fieldsAnchor : undefined}
      fields={group.fields} restricted={fieldAccess.restricted} restrictedStructure={fieldAccess.restrictedStructure}
      document={draft.values} disabled={!session.can_edit || locked} update={value=>set("values",value)}
      renderRowPreview={session.can_preview ? rowID => <FlexibleRowPreview key={rowID} rowID={rowID}
        contentID={article?.content_id} revision={article?.draft_revision} dirty={dirty} locked={saveBlocked}
        canListThemes={!!session.can_list_theme_releases}/> : undefined}/>}));
  const sideBoxes: ColumnBox[] = [
    {id:"publish", title:t("Publish"), anchor:"publication-box", className:"ps-publish-box", render:() => <PublishBox article={article}
      publicOrigin={session.public_origin} canEdit={session.can_edit} canPublish={session.can_publish} section={reusableSection}
      dirty={dirty} unsaved={unsaved} locked={locked} saveBlocked={saveBlocked} publishBlocked={publishBlocked} canCreate={types.length > 0}
      previewBlocked={locked || dirty || pendingBodySource || (!!previewTheme && (!previewTheme.id.trim() || !previewTheme.version.trim()))}
      preview={preview} previewProblem={previewProblem ? problemDetail(previewProblem) : undefined} onPreview={() => void createPreview()}
      previewOptions={<>
        <label className="ps-checkbox"><input type="checkbox" checked={!!previewTheme} disabled={locked} onChange={event =>
          changePreviewTheme(event.target.checked ? {id:"", version:""} : null)}/> {t("Preview an installed theme")}</label>
        {previewTheme && <PreviewThemePicker theme={previewTheme} change={changePreviewTheme}
          disabled={locked} canList={!!session.can_list_theme_releases}/>}
      </>}
      path={path} setPath={setPath} visibility={visibility} setVisibility={setVisibility} onPublish={publish} onWithdraw={withdraw}
      suggestedPath={suggestedArticlePath(types.find(type => type.type_id === selectedTypeID), draft.locale, draft.slug, session.site_dates?.time_zone,
        undefined, session.site_languages?.default ?? "en")}
      onTrash={() => void moveToTrash()} onBrowseRevisions={() => revealInBox(boxes, "revisions", "article-revisions-box", true)}
      password={article && article.visibility === "private" && !!article.published_revision ? <EnglishPanel>
        <ArticlePassword key={`${article.content_id}:${article.generation}`} article={article} publicOrigin={session.public_origin}
          disabled={locked} change={changePublicationPassword}/></EnglishPanel> : undefined}
      schedule={article && session.can_publish && !reusableSection ? <Scheduling article={article} path={path} visibility={visibility}
        blocked={publishBlocked} canOperate={session.can_operate} onStale={refreshConflict}/> : undefined}
      approval={article && reusableSection ? <EnglishPanel><SectionApproval key={`section-approval:${article.content_id}:${article.draft_revision}`}
        article={article} allowed={session.can_publish} blocked={saveBlocked || dirty}/></EnglishPanel> : undefined}/>},
    ...(!article ? [documentBox, languageBox] : []),
    ...(supported("categories") ? [{id:"categories", title:tx("Categories"), className:"ps-taxonomy-box ps-categories-box", render:() =>
      <CategoryBox canCreate={session.can_operate} locale={draft.locale} value={draft.termIDs} disabled={termsDisabled} change={value => set("termIDs", value)}/>}] : []),
    ...(supported("tags") ? [{id:"tags", title:tx("Tags"), className:"ps-taxonomy-box ps-tags-box", render:() =>
      <TagBox canCreate={session.can_operate} locale={draft.locale} value={draft.termIDs} disabled={termsDisabled} change={value => set("termIDs", value)}/>}] : []),
    ...(!reusableSection && supported("featured_image") ? [{id:"featured", title:t("Featured image"), className:"ps-featured-box", render:() => <FeaturedImageBox session={session}
      value={draft.featuredImage} media={typeof featuredSummary === "object" ? featuredSummary.media : undefined}
      loading={!!featuredID && featuredSummary === undefined} failed={featured.failed || featuredSummary === "failed"} onRetry={featured.retry}
      locale={draft.locale} disabled={!session.can_edit || locked} onChange={next => set("featuredImage", next)}/>}] : []),
    ...fieldBoxes.filter(box => box.position === "side"),
    ...(article ? [documentBox, languageBox] : []),
  ];
  const advancedBoxes: ColumnBox[] = [
    ...(seo.available && supported("seo") ? [{id:"seo", title:e("SEO"), className:"ps-article-seo", actions:seo.badge, render:() => seo.body}] : []),
    ...(article ? [
      {id:"workflow", title:e("Editorial workflow"), className:"ps-workflow-box", render:() => <div className="ps-editor-workflow">
        <section className="ps-metabox ps-panel"><EnglishPanel>
          <ArticleReviews article={article} session={session} blocked={saveBlocked || dirty} initiallyOpen={openReview} onStale={refreshConflict}/>
        </EnglishPanel></section>
        <section className="ps-metabox ps-panel"><EnglishPanel>
          <ArticleQuality key={"quality-findings:"+article.content_id} article={article} canEdit={session.can_edit} blocked={saveBlocked || dirty} initiallyOpen={openQuality}/>
          <QualityPolicy key={"review-policy:"+article.content_id} articleID={article.content_id} editable={session.can_edit && !locked}/>
        </EnglishPanel></section>
      </div>},
      {id:"revisions", title:e("Revisions"), anchor:"article-revisions-box", className:"ps-revisions-box", render:() => <EnglishPanel>
        <History article={article} blocked={saveBlocked || dirty} canRestore={session.can_edit} layoutName={layoutName} referenceScope={referenceScope}
          restore={revision => void perform(() => api(`/content/${article.content_id}/revisions/${revision}/restore`, "POST", undefined, article.version),
            "Revision {revision} restored as a new draft.", true, true, String(revision))}/>
      </EnglishPanel>},
      ...(session.can_moderate_discussion && supported("discussion") ? [{id:"discussion", title:e("Discussion"), className:"ps-discussion-box", render:() =>
        <EnglishPanel><Discussion articleID={article.content_id}/></EnglishPanel>}] : []),
      {id:"tools", title:t("Article tools"), anchor:"article-tools-box", className:"ps-article-tools", render:() => <div className="ps-article-tools-content">
        <div>
          <EnglishPanel><ReferenceUsage key={`usage:${article.content_id}`} endpoint={`/content/${article.content_id}/usage`} onOpen={onOpen}
            change={reusableSection && session.can_edit && !dirty && !locked
              ? {kind:"article", id:article.content_id, revision:article.draft_revision} : undefined}/></EnglishPanel>
          {session.can_operate && article.visibility === "public" && !!article.published_revision &&
            <EnglishPanel><ArticleDiagnostic key={article.content_id} id={article.content_id}/></EnglishPanel>}
          {session.can_operate && !reusableSection && !article.trashed && article.visibility === "public" && !!article.published_revision &&
            <ArticleModuleActions key={`${article.content_id}:${article.published_revision}:${article.generation}`}
              contentID={article.content_id} revision={article.published_revision}/>}
        </div>
        <div>
          <EnglishPanel>
            <ArticlePromotionLink key={`promotion-link:${article.content_id}`} article={article} disabled={saveBlocked || dirty}/>
            <ArticleSyndication key={`syndication:${article.content_id}`} id={article.content_id} locale={article.locale} disabled={saveBlocked || dirty}
              canEdit={session.can_edit} onChanged={async () => accept(await api<Article>(`/content/${article.content_id}`), true)}/>
            {canRedirect && <Redirects articleID={article.content_id} version={article.version} locale={article.locale}
              canonicalPath={article.path ?? ""} canOperate={session.can_operate} blocked={locked} change={changeRedirect} onStale={refreshConflict}
              initialPath={redirectPath} onFinish={onFinishRedirect}/>}
          </EnglishPanel>
          {redirectPath && !canRedirect && <p className="ps-notice" role="alert">{t("This article is unavailable as a redirect destination. Choose a published article from the 404 report.")}</p>}
        </div>
      </div>},
    ] : []),
    ...(article?.wordpress_attribution ? [{id:"attribution", title:t("WordPress attribution"), className:"ps-attribution-box", render:() => <dl>
      {article.wordpress_attribution?.author_id && <div><dt>{t("Mapped author ID")}</dt><dd>{article.wordpress_attribution.author_id}</dd></div>}
      {article.wordpress_attribution?.published_at && <div><dt>{t("Original publication (UTC)")}</dt><dd><time dateTime={article.wordpress_attribution.published_at}>{article.wordpress_attribution.published_at}</time></dd></div>}
    </dl>}] : []),
    ...(!fieldAccess.hidden ? [{id:"field-data", title:t("Custom field values JSON"), className:"ps-field-data-box", render:() => <>
      {rawFieldsReadOnly && schema && <p className="ps-muted">{t("Custom field JSON is read-only for your role.")}</p>}
      <textarea form="article-draft-form" lang={draft.locale || undefined} aria-label={t("Custom field values JSON")} className="ps-code" value={draft.values}
        onChange={event => set("values", event.target.value)} readOnly={rawFieldsReadOnly} disabled={!session.can_edit || locked} />
    </>}] : []),
  ];
  return <section className="ps-article-editor" aria-labelledby="article-heading">
    <div className="ps-editor-meta">
      <EditorScreenOptions boxes={[...sideBoxes, ...fieldBoxes.filter(box => box.position !== "side"), ...advancedBoxes]} state={boxes}/>
    </div>
    <div className="ps-page-heading ps-editor-heading">
      <div className="ps-editor-heading-actions">
        <h1 id="article-heading">{t(article ? "Edit article" : translationSource ? "New translation" : "New article")}</h1>
        {article && onNew && <button type="button" onClick={onNew} disabled={locked}>{t("New article")}</button>}
      </div>
      <div className="ps-editor-quick-links">
        {onBrowse && <button type="button" className="ps-quiet ps-editor-browse" onClick={onBrowse}>{t("All articles")}</button>}
        <a className="ps-publish-shortcut" href="#publication-box" onClick={event => {
          event.preventDefault();
          revealInBox(boxes, "publish", "publication-box");
        }}>{t("Publishing settings")}</a>
      </div>
      {!article && translationSource && <p className="ps-muted ps-editor-translation">{authoredTitle(t("Translating “{title}” from {locale} · revision {revision}")
        .replace("{locale}", () => translationSource.locale).replace("{revision}", String(translationSource.draft_revision)), translationSource)}</p>}
    </div>
    {problem && <p className="ps-notice" role="alert">{problem.prefix && <>{t(problem.prefix)} </>}
      {problemDetail(problem.detail)}{problem.suffix && <> {t(problem.suffix)}</>}
    </p>}
    {message && <p className="ps-notice ps-success" role="status"><span>{t(message.text).replace("{revision}", message.revision ?? "")}</span>
      {session.can_operate && message.eventID && <> <PublicationEventLink id={message.eventID} label={t("View publication event")}/></>}
    </p>}
    <EnglishPanel><DraftRecovery copies={recovery.copies} version={recoveryVersion} blocked={unsaved || locked}
      onRecover={copy => void recoverDraft(copy)} onDiscard={recovery.discard} /></EnglishPanel>
    {pendingRecovery && <EnglishPanel><RecoveryConflicts key={pendingRecovery.copy.id + "/" + pendingRecovery.copy.saved + "/" + pendingRecovery.version}
      conflicts={pendingRecovery.conflicts} revision={pendingRecovery.revision} onCancel={() => setPendingRecovery(undefined)}
      onApply={serverFields => void recoverDraft(pendingRecovery.copy, {version:pendingRecovery.version, serverFields})}/></EnglishPanel>}
    {dirty && recovery.unavailable && <p className="ps-notice" role="status">{t("Draft recovery storage is unavailable for these edits.")}</p>}
    {conflict && <section className="ps-notice" aria-labelledby="article-conflict">
      <h2 id="article-conflict">{t("A newer version is available")}</h2>
      <p>{authoredTitle(t("The server has draft revision {revision} of “{title}”. Your draft and publication inputs are still here.")
        .replace("{revision}", String(conflict.draft_revision)), conflict)}</p>
      {overlaps.length > 0 ? <EnglishPanel><RecoveryConflicts key={String(conflict.version)} concurrent conflicts={overlaps}
        revision={String(conflict.draft_revision)} onCancel={() => setOverlaps([])} onApply={choices => keepEdits(conflict, choices)}/></EnglishPanel> : <div className="ps-actions">
        <button type="button" onClick={() => keepEdits(conflict)}>{t("Keep my edits")}</button>
        <button type="button" onClick={() => { recovery.clearSaved(); accept(conflict, true); setConflict(null); setProblem(undefined); setMessage({text: "Latest revision loaded."}); }}>{t("Use latest revision")}</button>
      </div>}
    </section>}
    <div className="ps-editor-layout">
      <div className="ps-editor-main">
      <form id="article-draft-form" className="ps-edit-form" onSubmit={save} onInvalidCapture={event => { if (revealInvalidField(event.target)) event.preventDefault(); }}>
        <div className="ps-writing-column">
        {article && <LocaleTabs article={article} canTranslate={editableAcrossLocales} canReadSiteLanguages={!!session.can_operate}
          disabled={saveBlocked || dirty} onOpen={onOpen} onTranslate={locale => onTranslate(article, locale)}/>}
        <div className="ps-article-title">
          <label htmlFor={titleID}>{t("Title")}</label>
          <textarea id={titleID} rows={1} placeholder={t("Add a title")} lang={draft.locale || undefined} required value={draft.title}
            onChange={event => set("title", event.target.value.replace(/[\r\n]+/g, " "))}
            onKeyDown={event => {
              if (event.key === "Enter" && !event.nativeEvent.isComposing) {
                event.preventDefault();
                event.currentTarget.form?.querySelector<HTMLElement>(".rich-editor-input[contenteditable=true]")?.focus();
              }
            }}
            disabled={!session.can_edit || locked} maxLength={1024} />
        </div>
        <div className="ps-article-permalink">
          <span className="ps-permalink-label">{t("Permalink")}</span>
          {article?.visibility === "public" && article.path?.startsWith("/") && !article.path.startsWith("//")
            ? <a className="ps-permalink-url" href={new URL(article.path.split("/").map(encodeURIComponent).join("/"), session.public_origin).href} target="_blank" rel="noreferrer">{new URL(article.path, session.public_origin).href}</a>
            : <span className="ps-permalink-url ps-muted">{session.public_origin}{path || `/${draft.locale}/${draft.slug || "…"}`}</span>}
          <label className="ps-permalink-slug">{t("Slug")}<input form="article-draft-form" lang={draft.locale || undefined} value={draft.slug} onChange={event => set("slug", event.target.value)} disabled={!session.can_edit || locked} maxLength={512} /></label>
        </div>
        {fieldBoxes.some(box => box.position === "after_title") && <PostBoxColumn boxes={fieldBoxes.filter(box => box.position === "after_title")}
          state={boxes} labels={labels.postBox} className="ps-field-group-boxes ps-field-groups-after-title"/>}
        {bodyless ? bodylessNotice : <BlocksEditor value={draft.body} change={value => set("body", value)} disabled={!session.can_edit || locked}
          referenceScope={referenceScope} locale={draft.locale} savedOpaque={savedOpaque} session={session}
          onSourceDirty={setPendingBodySource} sectionOnly={reusableSection}
          flexibleRows={reusableSection ? undefined : fieldRows} focusFields={schema && fieldAccess.fields.length ? focusFields : undefined}
          post={schema?.definition.namespace === "core" && schema.definition.key === "post"}
          allowSections={types.some(item => item.key === reusableSectionType)}
          defaultEditor={editorMode(type?.settings?.editor)} rememberKey={article?.content_id ?? ""} inspectorHost={inspectorHost}
          onCanvasState={state => setCanvas(previous => previous.active === state.active && previous.selected === state.selected ? previous : state)}
          onShowSettings={() => setRevealBlock(count => count + 1)} />}
        </div>

        {(compose || shareArticle || suggestText || insertText || findImage || generateImage) && <EditorialTools>
          {({ExternalEditorial, AIComposition, AISuggestions, AIInsertions, AIMediaSuggestions, ArticleImageGeneration}) => <>
            {shareArticle && <ExternalEditorial
              key={`external:${article.content_id}:${article.version}:${account}:${session.role}:${session.locale}:${session.content_id}`}
              article={article} session={session} draft={draft} disabled={locked} onStagePending={setStagingProposal}
              openArtwork={openArtwork}
              apply={patch => setDraft(previous => ({...previous, ...patch}))}/>}
            {compose && <AIComposition
              scope={{draft_id:newFormID, type_id:selectedTypeID, locale:draft.locale}} session={session} draft={draft} disabled={locked}
              apply={next => setDraft(previous => ({...previous, title:next.title, body:next.body}))}/>}
            {suggestText && <AISuggestions key={`${article.content_id}:${article.version}:${recoveryAccount(session)}:${session.role}:${session.locale}:${session.content_id}`}
              article={article} session={session} draft={draft} disabled={locked}
              apply={next => setDraft(previous => ({...previous, title:next.title, body:next.body}))}/>}
            {insertText && <AIInsertions
              key={`insert:${article.content_id}:${article.version}:${recoveryAccount(session)}:${session.role}:${session.locale}:${session.content_id}`}
              article={article} session={session} body={draft.body} disabled={locked}
              apply={body=>setDraft(previous=>({...previous,body}))}/>}
            {findImage && <AIMediaSuggestions
              key={`media:${article.content_id}:${article.version}:${recoveryAccount(session)}:${session.role}:${session.locale}:${session.content_id}`}
              article={article} session={session} draft={draft} disabled={locked}
              apply={next=>setDraft(previous=>({...previous,body:next.body,featuredImage:next.featuredImage}))}/>}
            {generateImage &&
              <>
                <div hidden={!!artworkReview}>
                  {lastArtwork && <button type="button" disabled={locked} onClick={() => openArtwork(lastArtwork)}>{t("Review last approved artwork")}</button>}
                  <ArticleImageGeneration article={article} session={session} draft={draft} disabled={locked}
                    apply={next=>setDraft(previous=>({...previous,body:next.body,featuredImage:next.featuredImage}))}/>
                </div>
                {artworkReview && <ArticleImageGeneration key={artworkReview.attempt} article={article} session={session} draft={draft} disabled={locked}
                  approvedArtwork={artworkReview.artwork} closeArtwork={() => setArtworkReview(undefined)}
                  apply={next=>setDraft(previous=>({...previous,body:next.body,featuredImage:next.featuredImage}))}/>}
              </>}
          </>}
        </EditorialTools>}
        {article && session.can_edit && !reusableSection && !bodyless && <EnglishPanel><ClassicReviewPanel key={`${article.content_id}:${article.version}`}
          article={article} body={draft.body} disabled={locked} apply={value => set("body", value)} session={session}/></EnglishPanel>}
        {article && session.can_operate && session.can_edit && !session.locale && !referenceID(session.content_id ?? "") && !reusableSection && !bodyless &&
          <ACFBodyReviewPanel key={`${article.content_id}:${article.version}`} article={article} body={draft.body}
            disabled={locked} apply={value => set("body",value)} onStale={refreshConflict}/>}

        {schemaError && <p role="alert" className="ps-notice">{t("Could not load custom fields.")} <span lang="en">{schemaError}</span></p>}
        {fieldBoxes.some(box => box.position === "normal") && <PostBoxColumn boxes={fieldBoxes.filter(box => box.position === "normal")}
          state={boxes} labels={labels.postBox} className="ps-field-group-boxes"/>}
        {session.can_edit && selectedTypeID && <EnglishPanel><ModuleOverrides catalog={moduleFields} saved={article?.module_overrides} edits={overrideEdits}
          disabled={locked} change={(id, value) => setOverrideEdits(previous => {
            const next = {...previous, [id]: value};
            if (value === String(article?.module_overrides?.[id] ?? "")) delete next[id];
            return next;
          })} /></EnglishPanel>}
      </form>
      </div>
      <div className="ps-document-sidebar">
        <EditorSidebar blockMode={canvas.active} selected={canvas.selected} reveal={revealBlock} inspectorRef={setInspectorHost}
          top={<PostBoxColumn boxes={sideBoxes.filter(box => box.id === "publish")} state={boxes} labels={labels.postBox} className="ps-sidebar-publish"/>}>
          <PostBoxColumn boxes={sideBoxes.filter(box => box.id !== "publish")} state={boxes} labels={labels.postBox} label={e("Article settings")}/>
        </EditorSidebar>
      </div>
      <div className="ps-editor-supplement">
        {advancedBoxes.length > 0 && <PostBoxColumn boxes={advancedBoxes} state={boxes} labels={labels.postBox} label={e("Boxes under the editor")}
          className="ps-editor-metaboxes"/>}
      </div>
    </div>
  </section>;
}
