import {useEffect, useId, useLayoutEffect, useMemo, useRef, useState} from "react";
import type {FormEvent} from "react";
import {Notice, Snackbar, revealRow} from "@rcooler/react-admin";
import type {SnackbarNotice} from "@rcooler/react-admin";
import {useDeskLanguage, useDocumentTitle, useMessages} from "./desk-language";
import {formatDeskDateTime} from "./desk-time";
import {useTypeLabels} from "./features/types/type-labels";
import {languageLabel, SiteLanguageSelect} from "./site-language-select";
import {canonicalLocale} from "./canonical-locale";
import {articleMessages} from "./article-messages";
import type {ArticleMessage} from "./article-messages";
import type {ArticleRemovalNotice} from "./workspace-messages";
import {api, APIError, errorText, parseJSON, writeJSON, can, canSiteWide, canTrash} from "./api";
import type {Article, ArticleLayout, ContentType, Session, TypeSchema} from "./api";
import {BlocksEditor, blockEditorProblem, emptyBody, newID, savedOpaqueBlocks, withoutBlocks} from "./blocks";
import type {BlockCanvasState} from "./blocks";
import {Scheduling, instantLabel} from "./scheduling";
import {readSchedule, type Schedule} from "./schedule-api";
import {ConfirmDialog} from "./features/content/ui/confirm-dialog";
import {PublicationCanceled, useUnpreparedPictures} from "./features/editor/unprepared-pictures";
import {Redirects} from "./redirects";
import type {RedirectChange} from "./redirects";
import {FieldsEditor, flexibleRowChoices, initialFieldValues} from "./fields";
import {pruneDesign, readCatalog, readDesign, writeDesign} from "./features/editor/fields/design-model";
import type {DesignCatalog, DesignControl} from "./features/editor/fields/design-model";
import type {FlexibleRowChoice} from "./fields";
import {fieldRoot, parseFieldValues} from "./field-values";
import {Translations} from "./translations";
import {deskHref} from "./desk/router";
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
import {typeDisambiguatedLabel} from "./features/types/type-ref";
import {isReusableSectionType, SectionApproval} from "./sections";
import {ClassicReviewPanel} from "./classic-review";
import {ACFBodyReviewPanel} from "./acf-body-review";
import {useSEOBox} from "./article-seo";
import {EditorialTools} from "./editorial-tools";
import {ThemeReleaseBrowser} from "./theme-release-browser";
import {themeMessages} from "./theme-messages";
import type {ApprovedArtwork} from "./external-editorial";
import {useAdminPatternLabels} from "./desk/admin-pattern-labels";
import {moduleOn} from "./desk/modules";
import {EditorScreenOptions, revealInBox, useEditorBoxes} from "./features/editor/editor-boxes";
import {preferencesAccount} from "./features/editor/editor-preferences";
import {isFirstInvalidControl} from "./field-tabs";
import {editorMessages} from "./features/editor/editor-messages";
import {editorMode} from "./features/editor/blocks/editor-mode";
import {EditorSidebar} from "./features/editor/blocks/editor-sidebar";
import {FeaturedImageBox} from "./features/editor/featured-image-box";
import {fieldGroupBoxID, fieldGroups, translatedFields} from "./features/editor/field-groups";
import type {FieldGroup} from "./features/editor/field-groups";
import {LocaleSelector, useTranslationGroup} from "./features/editor/locale-selector";
import {PreviewGrants} from "./preview-grants";
import {usePreviewLinks, revokePreview, previewChanges} from "./use-preview-links";
import {PublishBox, type PublishPreview} from "./features/editor/publish-box";
import {duplicateArticle} from "./features/content/library/library-actions";
import {buildPageTree, displayItem, maxPageTreeDepth, placementParents} from "./features/pages/page-tree-model";
import type {PageNode} from "./features/pages/page-tree-model";
import {loadPageTree, placePage, removePage} from "./features/pages/pages-api";
import type {PageTreeData, PageTreeNodeData} from "./features/pages/pages-api";
import {PostBoxColumn} from "./features/editor/ui/postbox-column";
import type {ColumnBox} from "./features/editor/ui/postbox-column";
import {languageChoices, publicPathDisplay, publicURLDisplay, siteLanguagesForGarden, suggestedArticlePath} from "./features/settings/permalinks";
import {GardenSelect, useNewItemGarden} from "./desk/garden-switcher";
import {gardensMessages} from "./features/settings/gardens-messages";
import {ItemGardenProvider} from "./hooks/use-item-garden";
import {SiteLocalesProvider} from "./hooks/use-site-locales";
import {presenceMessages} from "./features/editor/presence/presence-messages";
import {PresenceAvatars, PresenceContext, PresenceScope, TakeOverButton} from "./features/editor/presence/presence-ui";
import {articlePath, useEditingPresence} from "./features/editor/presence/use-editing-presence";
import type {PresenceEditor, SavedActor, SavedEvent} from "./features/editor/presence/use-editing-presence";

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
  const [[link], setLinks] = usePreviewLinks<PublishPreview>();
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
      previewChanges.dispatchEvent(new Event("created"));
      setLinks([{...response, url:previewURL(response.url), revision, theme}]);
    } catch (error) { setProblem(errorText(error)); }
    finally { setBusy(false); }
  };
  const revoke = async () => {
    if (!link || busy) return;
    setBusy(true); setProblem("");
    try {
      await revokePreview(endpoint, link.id);
      setLinks([]);
    } catch (error) { setProblem(errorText(error)); } finally { setBusy(false); }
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
        <span className="ps-muted">{t("Expires {time}").replace("{time}", formatDeskDateTime(link.expires_at, deskLocale))}</span>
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

/** Suggests a URL slug from any language's title, keeping Unicode letters and digits. */
export function suggestSlugFromTitle(title: string): string {
  return title
    .normalize("NFC")
    .toLowerCase()
    .replace(/[^\p{L}\p{N}]+/gu, "-")
    .replace(/^-+|-+$/g, "")
    .slice(0, 80)
    .replace(/-+$/g, "");
}

/** A new translation starts with its source edition's slug and featured image. */
function startingDraft(article: Article | null, preferredLocale: string, source: Article | null) {
  const draft = draftFromArticle(article, preferredLocale);
  return !article && source
    ? {...draft, slug: source.slug, featuredImage: source.featured_image_version_id ?? ""}
    : draft;
}

/** Every category or tag that a garden has in a language, for the terms a translation takes from its source. */
async function termIDsIn(kind: "category" | "tag", locale: string, gardenID: string | undefined, signal: AbortSignal): Promise<string[]> {
  const ids: string[] = [];
  const query = new URLSearchParams({locale, kind, limit: "100"});
  if (gardenID) query.set("garden_id", gardenID);
  for (;;) {
    const page = await api<{items?: {term_id: string}[]; next?: string}>(`/taxonomy/terms?${query}`, "GET", undefined, undefined, signal);
    ids.push(...(page.items ?? []).map(item => item.term_id));
    if (!page.next || page.next === query.get("after")) return ids;
    query.set("after", page.next);
  }
}

/** A new translation's address: what the type's permalink template suggests, else the slug under the
 * language's prefix (none for the host's default language). */
function translationPath(type: ContentType | undefined, locale: string, slug: string, session: Session, main: string) {
  if (!locale || !slug) return "";
  return suggestedArticlePath(type, locale, slug, session.site_dates?.time_zone, undefined, main) || (locale === main ? `/${slug}` : `/${locale}/${slug}`);
}

function filterPageTreeBranch(nodes: readonly PageNode[], excludeID?: string): PageNode[] {
  if (!excludeID) return [...nodes];
  return nodes
    .filter(node => node.id !== excludeID)
    .map(node => ({...node, children: filterPageTreeBranch(node.children, excludeID)}));
}

function editorPath(article: Article | null | undefined): string {
  return article?.path ?? (article?.last_path && !article.last_path_taken ? article.last_path : "");
}

/** Per-article editing, publishing, and SEO permissions, falling back to session-level capabilities. */
export function articlePermissions(
  session: Pick<Session, "capabilities">,
  article: Pick<Article, "can_edit" | "can_publish" | "can_edit_seo"> | null,
) {
  const canEditArticle = article ? (article.can_edit ?? can(session, "content")) : can(session, "content");
  const canPublishArticle = article ? (article.can_publish ?? can(session, "publish")) : can(session, "publish");
  const canEditSEOArticle = article
    ? (article.can_edit_seo ?? (can(session, "content") && can(session, "seo")))
    : (can(session, "content") && can(session, "seo"));
  return {canEditArticle, canPublishArticle, canEditSEOArticle};
}

/** Hide the bodyless content-type note before a new translation draft has been created. */
export function showBodylessNotice(bodyless: boolean, article: Pick<Article, "content_id"> | null, translationSource: Pick<Article, "content_id"> | null): boolean {
  return bodyless && (!!article || !translationSource);
}

export function ArticleEditor({initial, session, types, onSaved, onTrashed, onDirty, translationSource, translationLocale, initialTypeID, onTranslate, onOpen, redirectPath, onFinishRedirect, openReview, openQuality, onBrowse, onNew}: {
  initial: Article | null; session: Session; types: ContentType[]; onSaved: (article: Article) => void; onDirty: (dirty: boolean) => void;
  onTrashed: (article: Article, message: ArticleRemovalNotice, eventID?: string) => void;
  translationSource: Article | null; onTranslate: (source: Article, locale?: string) => void; onOpen: (id: string) => void;
  /** The language a new translation starts in, when its tab named one. */
  translationLocale?: string;
  /** A new draft starts with this content type ID (resolved from /admin/articles/new?type=), else the first type. */
  initialTypeID?: string;
  redirectPath: string; onFinishRedirect: () => void; openReview: boolean; openQuality: boolean;
  onBrowse?: () => void; onNew?: () => void;
}) {
  const {locale: deskLocale} = useDeskLanguage();
  const t = useMessages(articleMessages);
  const newItem = useNewItemGarden(session);
  const newLocales = languageChoices(session, newItem.garden?.garden_id);
  const preferredLocale = (translationSource && translationLocale) || session.locale || (translationSource ? ""
    : newLocales.length && !newLocales.includes("en") ? newLocales[0] : "en");
  const [article, setArticle] = useState(initial);
  const {canEditArticle, canPublishArticle, canEditSEOArticle} = articlePermissions(session, article);
  const [newFormID] = useState(newID);
  const [draft, setDraft] = useState(() => startingDraft(initial, preferredLocale, translationSource));
  const [overrideEdits, setOverrideEdits] = useState<Record<string, string>>({});
  const defaultTypeID = (initialTypeID ? types.find(type => type.type_id === initialTypeID)?.type_id : undefined) ?? types[0]?.type_id ?? "";
  const [typeID, setTypeID] = useState(initial?.type_id ?? translationSource?.type_id ?? defaultTypeID);
  const [slugTouched, setSlugTouched] = useState(() => Boolean(initial?.slug || translationSource?.slug));
  const [pathTouched, setPathTouched] = useState(() => Boolean(editorPath(initial)));
  const [path, setPath] = useState(() => editorPath(initial));
  const [visibility, setVisibility] = useState(initial?.visibility ?? "public");
  const [initialPassword, setInitialPassword] = useState("");
  const [conflict, setConflict] = useState<Article | null>(null);
  const [overlaps, setOverlaps] = useState<RecoveryConflict[]>([]);
  const [artworkReview, setArtworkReview] = useState<{artwork:ApprovedArtwork; attempt:number}>();
  const [lastArtwork, setLastArtwork] = useState<ApprovedArtwork>();
  const [busy, setBusy] = useState(false);
  const [outstandingProposal, setOutstandingProposal] = useState("");
  const [termsBusy, setTermsBusy] = useState(false);
  const [stagingProposal, setStagingProposal] = useState(false);
  const [pendingBodySource, setPendingBodySource] = useState(false);
  const [message, setMessage] = useState<{text: ArticleMessage; eventID?: string; revision?: string; dropped?: string[]; liveURL?: string; previewURL?: string}>();
  const [linkCopied, setLinkCopied] = useState(false);
  const [problem, setProblem] = useState<{detail: string; prefix?: ArticleMessage; suffix?: ArticleMessage}>();
  const reportProblem = (detail: string, prefix?: ArticleMessage, suffix?: ArticleMessage) => setProblem({detail, prefix, suffix});
  const [previews, setPreviews] = usePreviewLinks<PublishPreview>();
  const [preview, setPreview] = useState<string | null>(null);
  const [prefixRename, setPrefixRename] = useState<{old_prefix: string; new_prefix: string; can_rename: boolean; items: {content_id: string; locale: string; title: string; current_path: string; new_path: string; conflict?: string}[]} | null>(null);
  const [prefixRenameBusy, setPrefixRenameBusy] = useState(false);
  const [prefixRenameDone, setPrefixRenameDone] = useState("");
  const [previewTheme, setPreviewTheme] = useState<PreviewTheme | null>(null);
  const [previewProblem, setPreviewProblem] = useState("");
  const [recoveredSource, setRecoveredSource] = useState<Article>();
  const [layouts, setLayouts] = useState<ArticleLayout[] | null>();
  // The design scale of the active theme: what editors may choose for blocks and modules.
  const [designCatalog, setDesignCatalog] = useState<DesignCatalog>();
  const [layoutAttempt, setLayoutAttempt] = useState(0);
  useEffect(() => {
    const request = new AbortController();
    api<{layouts?: unknown; design?: unknown}>("/layouts", "GET", undefined, undefined, AbortSignal.any([request.signal, AbortSignal.timeout(10_000)])).then(result => {
      const entries = result?.layouts;
      if (!Array.isArray(entries) || !entries.every(layout => typeof layout?.key === "string" && typeof layout.label === "string")) {
        throw new Error("Invalid article layout catalog.");
      }
      if (!request.signal.aborted) { setLayouts(entries); setDesignCatalog(readCatalog(result.design)); }
    }).catch(() => {
      if (!request.signal.aborted) setLayouts(null);
    });
    return () => request.abort();
  }, [layoutAttempt]);
  // A new article starts with the editor defaults of its root fields, as its saved baseline.
  const [startingValues, setStartingValues] = useState<{scope: string; values: string}>();
  const baseline = useMemo(() => {
    const saved = startingDraft(article, preferredLocale, translationSource);
    return !article && startingValues ? {...saved, values: startingValues.values} : saved;
  }, [article, preferredLocale, startingValues, translationSource]);
  const savedOpaque = useMemo(() => savedOpaqueBlocks(article?.body), [article?.body]);
  const selectedTypeID = typeID || defaultTypeID;
  const schemaScope = JSON.stringify([selectedTypeID, session.role, session.locale]);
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
  // The heading and the browser tab name the article's type: "Edit page", "New post".
  const typeLabels = useTypeLabels();
  const headingType = types.find(type => type.type_id === (article?.type_id ?? selectedTypeID));
  const heading = !article && translationSource ? t("New translation")
    : headingType ? (article ? typeLabels(headingType).edit : typeLabels(headingType).create) : t(article ? "Edit article" : "New article");
  useDocumentTitle(article && (draft.title || article.title) ? `${heading}: ${draft.title || article.title}` : heading);
  const schema = schemaState?.scope === schemaScope ? schemaState.schema : undefined;
  const schemaError = schemaState?.scope === schemaScope ? schemaState.error : undefined;
  const source = recoveredSource ?? translationSource;
  const creatingTranslation = !article && !!source;
  const schemaFields = useMemo(() => {
    const fields = schema?.definition.fields ?? [];
    return creatingTranslation ? translatedFields(fields) : fields;
  }, [schema, creatingTranslation]);
  useEffect(() => {
    if (!creatingTranslation || !source?.term_ids?.length || !draft.locale) return;
    const sourceSet = new Set(source.term_ids);
    const controller = new AbortController();
    Promise.all([
      termIDsIn("category", draft.locale, source.garden_id, controller.signal).catch(() => []),
      termIDsIn("tag", draft.locale, source.garden_id, controller.signal).catch(() => []),
    ]).then(([cats, tags]) => {
      if (controller.signal.aborted) return;
      const available = new Set([...cats, ...tags]);
      const matched = [...sourceSet].filter(id => available.has(id)).sort().join(",");
      if (matched) {
        setDraft(prev => prev.termIDs === "" ? {...prev, termIDs: matched} : prev);
      }
    });
    return () => controller.abort();
  }, [creatingTranslation, source?.content_id, draft.locale]);

  useEffect(() => {
    if (article || translationSource || !schema) return;
    if (startingValues?.scope === schemaScope) return;
    const seeded = writeJSON(initialFieldValues(schemaFields), true);
    setStartingValues({scope: schemaScope, values: seeded});
    setDraft(previous => previous.values === "[]" || previous.values === startingValues?.values ? {...previous, values: seeded} : previous);
  }, [article, translationSource, schema, schemaScope]);
  const fieldsAnchor = useId();
  const titleID = useId();
  const fieldRows = useMemo(() => {
    const fields = schemaFields;
    const isThemePublic = (f: {public?: boolean; visibility?: string}) => f.visibility ? f.visibility !== "private" : !!f.public;
    const flexible = fields.some(field => (field.parent_id ?? fieldRoot) === fieldRoot &&
      field.kind === "container" && field.one_layout && isThemePublic(field) &&
      fields.some(layout => layout.parent_id === field.id && layout.kind === "container" && isThemePublic(layout)));
    if (!flexible) return;
    return flexibleRowChoices(fields,parseFieldValues(draft.values) ?? []);
  },[schemaFields,draft.values]);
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
    if (target) revealRow(target);
    const hiddenPanel = target && target.closest('[role="tabpanel"][hidden]');
    if (hiddenPanel) {
      const tab = document.getElementById(hiddenPanel.getAttribute("aria-labelledby") ?? "");
      if (tab instanceof HTMLButtonElement) tab.click();
      requestAnimationFrame(() => (target?.closest('[role="tabpanel"][hidden]') ? heading : target)?.focus());
    } else (target || heading)?.focus();
  }
  const draftEdits = useMemo(() => {
    const edits: Partial<typeof draft> = {};
    for (const key of Object.keys(draft) as (keyof typeof draft)[]) if (draft[key] !== baseline[key]) edits[key] = draft[key];
    return edits;
  }, [draft, baseline]);
  const dirty = Object.keys(overrideEdits).length > 0 || Object.keys(draftEdits).length > 0 ||
    (!article && !translationSource && selectedTypeID !== defaultTypeID);
  useEffect(() => setPreviews([]), [article?.content_id, setPreviews]);
  useEffect(() => {
    setPreview(null);
    setPreviewProblem("");
  }, [article?.content_id, article?.draft_revision, dirty]);
  const unsaved = dirty || pendingBodySource || (article != null && ((pathTouched && path !== editorPath(article)) || visibility !== (article.visibility ?? "public")));
  const canRedirect = can(session, "seo") && article?.visibility === "public" && !!article.published_revision;
  useEffect(() => onDirty(unsaved || (canRedirect && !!redirectPath)), [unsaved, canRedirect, redirectPath, onDirty]);
  const group = useTranslationGroup(article ?? source);
  const occupied = !!group?.taken.has(draft.locale.trim().toLowerCase());
  const translationBlocked = !article && !!source && (!group || occupied);
  const recoveryBase = article ?? source;
  const recoveryVersion = String(recoveryBase?.version ?? "");
  const account = canEditArticle ? recoveryAccount(session) : "";
  const artworkKey = article && account && can(session, "media") && session.ai_image_generation ?
    `pressprout:approved-artwork:${JSON.stringify([account, session.role, session.locale, article.content_id])}` : "";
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
  const scope = article ? `article:${article.content_id}` : source ? `translation:${source.content_id}` : "new";
  const recoverySnapshot = useMemo(() => dirty ? {version: recoveryVersion, revision: String(recoveryBase?.draft_revision ?? ""),
    locale: draft.locale, typeID: selectedTypeID,
    edits: scope === "new" && startingValues?.scope === schemaScope ? {...draftEdits, values:draft.values} : draftEdits,
    overrides: overrideEdits} : undefined,
  [dirty, recoveryVersion, recoveryBase?.draft_revision, draft.locale, selectedTypeID, draftEdits, overrideEdits, scope, startingValues, schemaScope, draft.values]);
  const recovery = useDraftRecovery(account, scope, recoverySnapshot);
  const moduleFields = useModuleFields(canEditArticle ? selectedTypeID : "");
  const [pendingRecovery, setPendingRecovery] = useState<{copy: RecoveryCopy; version: string; revision: string; conflicts: RecoveryConflict[]}>();
  // Who else has the article open, the places they hold, and every saved revision to merge.
  const pt = useMessages(presenceMessages);
  const editorRoot = useRef<HTMLElement>(null);
  const liveSyncRef = useRef<(event?: SavedEvent, attempt?: number) => Promise<void>>(async () => undefined);
  const liveTakenRef = useRef<(path: string, by?: PresenceEditor) => void>(() => undefined);
  const [liveNotice, setLiveNotice] = useState<SnackbarNotice | null>(null);
  const [conflictActor, setConflictActor] = useState("");
  const live = useEditingPresence({contentID: session.live_editing ? article?.content_id : undefined, userID: session.user_id, canLock: canEditArticle || canEditSEOArticle,
    root: editorRoot, onSaved: event => void liveSyncRef.current(event), onChanged: () => void liveSyncRef.current(),
    onTaken: (path, by) => liveTakenRef.current(path, by)});
  const locked = busy || termsBusy || !!conflict || !!pendingRecovery || !!live.exclusiveHolder;
  const saveBlocked = translationBlocked || locked || stagingProposal || pendingBodySource;
  // An item stays in its garden, a translation joins its source, and a new item goes into the garden chosen for it.
  const gardenID = article?.garden_id ?? source?.garden_id ?? newItem.garden?.garden_id;
  const choosesGarden = !article && !source && newItem.gardens.length > 1;
  const awaitsGarden = choosesGarden && !gardenID;
  const articleLanguages = siteLanguagesForGarden(session, gardenID);
  const currentType = types.find(item => item.type_id === (article?.type_id ?? selectedTypeID));
  const currentSuggestedPath = suggestedArticlePath(currentType, draft.locale, draft.slug, session.site_dates?.time_zone,
    undefined, articleLanguages?.default ?? "en");
  useEffect(() => {
    if (!article?.published_revision && !pathTouched && currentSuggestedPath) {
      setPath(currentSuggestedPath);
    }
  }, [article?.published_revision, pathTouched, currentSuggestedPath]);
  const [pageTree, setPageTree] = useState<PageTreeData | null>(null);
  const [savedParentPage, setSavedParentPage] = useState("");
  const [parentPage, setParentPage] = useState("");
  const [parentPageTouched, setParentPageTouched] = useState(false);
  const isCorePageType = currentType?.key === "page" && (currentType.namespace ?? "core") === "core";
  const pageTreeGarden = session.gardens?.find(garden => garden.garden_id === gardenID);
  const pageTreeGardenKey = pageTreeGarden && !pageTreeGarden.main ? pageTreeGarden.key : "";
  const canEditParentPage = canEditArticle && !session.locale && !isReusableSectionType(currentType) && !creatingTranslation && !awaitsGarden && isCorePageType;
  useEffect(() => {
    if (!canEditParentPage) { setPageTree(null); return; }
    const controller = new AbortController();
    loadPageTree(controller.signal, "", "", pageTreeGardenKey).then(data => {
      if (controller.signal.aborted) return;
      setPageTree(data);
      const existing = article?.translation_group_id
        ? data.nodes.find(node => node.translation_group_id === article.translation_group_id)
        : undefined;
      const current = existing ? (existing.parent_group_id || "__root__") : "";
      setSavedParentPage(current);
      if (!parentPageTouched) setParentPage(current);
    }, () => {
      if (!controller.signal.aborted) setPageTree(null);
    });
    return () => controller.abort();
  }, [canEditParentPage, pageTreeGardenKey, article?.translation_group_id]);
  const parentPageDirty = canEditParentPage && pageTree !== null && parentPage !== savedParentPage;
  const parentPageChoices = useMemo(() => {
    if (!pageTree) return [];
    const treeNodes = filterPageTreeBranch(buildPageTree(pageTree.nodes), article?.translation_group_id);
    const defaultLocale = articleLanguages?.default ?? "en";
    const titleOf = (data: PageTreeNodeData) => displayItem(data, draft.locale || defaultLocale, defaultLocale)?.title.trim() || t("Untitled article");
    return placementParents(treeNodes, titleOf, session.limits?.max_page_tree_depth ?? maxPageTreeDepth);
  }, [pageTree, article?.translation_group_id, articleLanguages?.default, draft.locale, session.limits?.max_page_tree_depth, t]);
  const syncParentPage = async (target: Article) => {
    if (!parentPageDirty || !target.translation_group_id || !pageTree) return;
    const applyWith = async (treeData: PageTreeData) => {
      if (parentPage === "") {
        await removePage(target.translation_group_id!, treeData.version);
      } else {
        const parentID = parentPage === "__root__" ? undefined : parentPage;
        const siblings = treeData.nodes.filter(node => (node.parent_group_id ?? "") === (parentID ?? "") && node.translation_group_id !== target.translation_group_id).length;
        await placePage(target.translation_group_id!, parentID, siblings, treeData.version);
      }
    };
    try {
      await applyWith(pageTree);
    } catch (error) {
      if (error instanceof APIError && error.status === 412) {
        const fresh = await loadPageTree(undefined, "", "", pageTreeGardenKey);
        await applyWith(fresh);
      } else {
        throw error;
      }
    }
    const refreshed = await loadPageTree(undefined, "", "", pageTreeGardenKey).catch(() => null);
    if (refreshed) setPageTree(refreshed);
    setSavedParentPage(parentPage);
    setParentPageTouched(false);
  };
  // Another garden has other terms and languages: a new item that changes gardens starts without those of the first.
  const termGarden = useRef(gardenID);
  useEffect(() => {
    if (termGarden.current === gardenID) return;
    termGarden.current = gardenID;
    if (!article && !source) setDraft(previous => ({...previous, termIDs: "",
      locale: newLocales.includes(previous.locale) ? previous.locale : preferredLocale}));
  }, [gardenID, article, source]);
  const publishBlocked = saveBlocked || dirty;
  const serverPublicURL = article?.public_url && /^https?:\/\//i.test(article.public_url) ? article.public_url : undefined;
  const publicURL = serverPublicURL || publicURLDisplay(session.public_origin, article?.path, articleLanguages);
  const rowDesign: DesignControl | undefined = designCatalog ? {
    catalog: designCatalog,
    of: id => readDesign(draft.body)[id.toLowerCase()],
    change: (id, next) => setDraft(previous => ({...previous, body: writeDesign(previous.body, id, next)})),
    disabled: !canEditArticle || locked, url: publicURL,
  } : undefined;
  const referenceScope = JSON.stringify([selectedTypeID, article?.content_id, translationSource?.content_id,
    session.username, session.role, session.locale]);
  const featuredID = referenceID(draft.featuredImage);
  const featured = useReferenceSummaries("media", referenceScope, [featuredID]);
  const featuredSummary = featured.lookup(featuredID);
  const set = (key: keyof typeof draft, value: string) => setDraft(previous => ({...previous, [key]: value}));
  const accept = (updated: Article, reload: boolean, preservePublication = false) => {
    setArticle(previous => previous && previous.content_id === updated.content_id ? {
      ...updated,
      can_edit: updated.can_edit ?? previous.can_edit,
      can_publish: updated.can_publish ?? previous.can_publish,
      can_edit_seo: updated.can_edit_seo ?? previous.can_edit_seo,
    } : updated);
    if (reload) {
      setPendingBodySource(false);
      setDraft(draftFromArticle(updated, preferredLocale));
      setOverrideEdits({});
    }
    if (!preservePublication || path === editorPath(article)) {
      const nextPath = editorPath(updated);
      if (nextPath || !preservePublication) {
        setPath(nextPath);
        if (updated.published_revision) setPathTouched(false);
      }
    }
    if (!preservePublication || visibility === (article?.visibility ?? "public")) setVisibility(updated.visibility ?? "public");
    onSaved(updated);
  };
  const refreshConflict = async (base = recoveryBase) => {
    if (!base) return;
    const latest = await api<Article>(`/content/${base.content_id}`);
    if (String(latest.version) !== String(base.version)) setConflict(latest);
  };
  const recoverDraft = async (candidate: RecoveryCopy, selected?: {version: string; serverFields: Set<string>}) => {
    if (!account || !scope || !isFreshRecovery(candidate) || unsaved || busy || conflict || (pendingRecovery && !selected)) return;
    setBusy(true); setProblem(undefined);
    try {
      const current = await api<Session>("/session");
      if (!can(current, "content") || recoveryAccount(current) !== account) {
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
      const base = startingDraft(article ? latest ?? article : null, copy.locale, latest ?? source);
      if (scope === "new") {
        // Older copies omit unchanged defaults. Initialize the recovered type
        // before applying edits so an explicit empty array stays empty.
        const recoveredScope = JSON.stringify([copy.typeID, session.role, session.locale]);
        if (startingValues?.scope === recoveredScope) base.values = startingValues.values;
        else {
          const recoveredSchema = copy.typeID === selectedTypeID && schema ? schema : await api<TypeSchema>(`/types/${copy.typeID}`);
          base.values = writeJSON(initialFieldValues(recoveredSchema.definition.fields ?? []), true);
          setStartingValues({scope:recoveredScope, values:base.values});
        }
      }
      let edits = copy.edits, overrides = copy.overrides;
      if (article && latest && changed && copy.revision !== String(latest.draft_revision)) {
        const prior = await api<RecoveryBase>(`/content/${latest.content_id}/revisions/${copy.revision}`).catch(error => {
          if (error instanceof APIError && error.status === 404) {
            throw new Error("The original revision is unavailable. Your edits are still saved in this browser, but they cannot be merged automatically.");
          }
          throw error;
        });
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
      setPendingRecovery(undefined);
      if (latest && article) accept(latest, false);
      if (!article && latest && source) {
        setRecoveredSource(latest);
      }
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
    if (path === editorPath(article)) setPath(editorPath(latest));
    if (visibility === (article?.visibility ?? "public")) setVisibility(latest.visibility ?? "public");
    setDraft({...rebased, ...merged.edits}); setArticle(latest); onSaved(latest);
    setOverrideEdits(merged.overrides); setOverlaps([]);
    setConflict(null); setProblem(undefined); setMessage({text: "Current version loaded. Review your edits before saving again."});
  };
  const savedName = (actor: SavedActor) => actor.kind === "key" ? pt("Integration key “{client}” of {name}", {client: actor.client ?? "", name: actor.name})
    : actor.kind === "agent" ? pt("{client}, on behalf of {name}", {client: actor.client ?? "", name: actor.name}) : actor.name;
  const placeLabel = (path: string) => {
    if (path === "title") return pt("the title");
    if (path === "slug") return pt("the slug");
    if (path === articlePath) return pt("the whole article");
    if (path.startsWith("block:")) {
      const blocks = Array.from(editorRoot.current?.querySelectorAll<HTMLElement>(".ps-block[data-block-id]") ?? []);
      const at = blocks.findIndex(block => block.dataset.blockId === path.slice("block:".length));
      return at < 0 ? pt("a block") : pt("block {number}", {number: String(at + 1)});
    }
    return pt("a custom field");
  };
  // A revision saved elsewhere merges into this draft with the "Keep my edits" merge: an editor
  // without edits sees it at once, separate places merge silently, overlaps open the chooser.
  const pendingLive = useRef<SavedEvent | null | undefined>(undefined);
  const liveRequest = useRef(0);
  const liveRetry = useRef<number | undefined>(undefined);
  const [missedLive, setMissedLive] = useState<{event?: SavedEvent}>();
  const applyLive = useRef<(latest: Article, event?: SavedEvent, refreshPublication?: boolean) => void>(() => undefined);
  useLayoutEffect(() => () => {
    window.clearTimeout(liveRetry.current);
    liveRequest.current++;
    pendingLive.current = undefined;
  }, [article?.content_id]);
  const liveSync = async (event?: SavedEvent, attempt = 0) => {
    if (!article) return;
    window.clearTimeout(liveRetry.current);
    const request = ++liveRequest.current;
    if (busy || pendingRecovery) {
      pendingLive.current = event ?? pendingLive.current ?? null;
      return;
    }
    setMissedLive(undefined);
    let latest: Article;
    try { latest = await api<Article>(`/content/${article.content_id}`); }
    catch (error) {
      if (request !== liveRequest.current) return;
      const transient = !(error instanceof APIError) || error.status >= 500 || [408, 429].includes(error.status);
      if (transient && attempt < 3) {
        liveRetry.current = window.setTimeout(() => void liveSyncRef.current(event, attempt + 1), 500 * 2 ** attempt);
      } else setMissedLive({event});
      return;
    }
    if (request === liveRequest.current) applyLive.current(latest, event);
  };
  // Read the draft and its edits from the latest committed render. The operator
  // may have typed, started saving or resolved a conflict during the GET.
  const mergeLive = (latest: Article, event?: SavedEvent, refreshPublication = false) => {
    if (!article || latest.content_id !== article.content_id || BigInt(latest.version) <= BigInt(article.version)
      || (conflict && BigInt(latest.version) <= BigInt(conflict.version))) return;
    if (busy || pendingRecovery) {
      pendingLive.current = event ?? pendingLive.current ?? null;
      return;
    }
    const who = event && String(event.revision) === String(latest.draft_revision) ? savedName(event.actor) : "";
    if (conflict) {
      setConflictActor(who);
      setConflict(latest);
      setOverlaps([]);
      return;
    }
    const revision = String(latest.draft_revision);
    // Publication, redirects or a password changed without a new revision: the next write
    // meets the usual version check, so open forms there are reviewed, not overwritten.
    if (String(latest.draft_revision) === String(article.draft_revision)) {
      if (refreshPublication) accept(latest, false, true);
      return;
    }
    if (pendingBodySource || stagingProposal) {
      setConflictActor(who);
      setConflict(latest);
      return;
    }
    if (!dirty) {
      accept(latest, true, true);
      if (who) setLiveNotice({id: Date.now(), message: pt("{name} saved revision {revision}. The editor shows it.", {name: who, revision})});
      return;
    }
    const rebased = draftFromArticle(latest, preferredLocale);
    const merged = mergeDraftEdits(baseline, rebased, draftEdits, article.module_overrides, latest.module_overrides, overrideEdits);
    if (merged.conflicts.length) {
      setConflictActor(who);
      setConflict(latest);
      setOverlaps(merged.conflicts);
      return;
    }
    if (path === editorPath(article)) setPath(editorPath(latest));
    if (visibility === (article.visibility ?? "public")) setVisibility(latest.visibility ?? "public");
    setDraft({...rebased, ...merged.edits}); setArticle(latest); onSaved(latest);
    setOverrideEdits(merged.overrides);
    if (who) setLiveNotice({id: Date.now(), message: pt("{name} saved revision {revision}. Their changes are merged into your draft.", {name: who, revision})});
  };
  useLayoutEffect(() => {
    liveSyncRef.current = liveSync;
    applyLive.current = mergeLive;
  });
  liveTakenRef.current = (place, by) => setLiveNotice({id: Date.now(), message: pt("{name} took over {place}. Your edits there are still in your draft.",
    {name: by?.name ?? "", place: placeLabel(place)})});
  useEffect(() => {
    if (busy || pendingRecovery || pendingLive.current === undefined) return;
    const event = pendingLive.current;
    pendingLive.current = undefined;
    void liveSyncRef.current(event ?? undefined);
  }, [busy, pendingRecovery]);
  useEffect(() => { if (!conflict) setConflictActor(""); }, [conflict]);
  const bodyHasPictures = (node: unknown): boolean => {
    if (!node || typeof node !== "object") return false;
    if (Array.isArray(node)) return node.some(bodyHasPictures);
    const obj = node as Record<string, unknown>;
    if (obj.type === "core.image" || obj.type === "core.gallery") return true;
    return (Array.isArray(obj.blocks) && obj.blocks.some(bodyHasPictures)) ||
      (Array.isArray(obj.children) && obj.children.some(bodyHasPictures));
  };
  const pictures = useUnpreparedPictures();
  const publishRevision = async (saved: Article) => {
    if (saved.featured_image_version_id || bodyHasPictures(saved.body)) {
      await pictures.check(saved.content_id, saved.draft_revision);
    }
    const previousPath = saved.path ?? "";
    const effectivePath = path.trim() || suggestedArticlePath(currentType, saved.locale, saved.slug, session.site_dates?.time_zone, undefined, articleLanguages?.default ?? "en");
    const payload: Record<string, unknown> = {revision: saved.draft_revision, path: effectivePath, visibility};
    if (visibility === "private" && !saved.published_revision && initialPassword) {
      payload.password = initialPassword;
    }
    const published = await api<Article>(`/content/${saved.content_id}/publication`, "POST", payload, saved.version);
    if (payload.password) setInitialPassword("");
    if (previousPath && published.path && previousPath !== published.path && previousPath !== "/" && published.path !== "/") {
      const gardenParam = saved.garden_id ? `?garden_id=${encodeURIComponent(saved.garden_id)}` : "";
      api<{old_prefix: string; new_prefix: string; can_rename: boolean; items: {content_id: string; locale: string; title: string; current_path: string; new_path: string; conflict?: string}[]}>(
        `/routes/rename-prefix/preview${gardenParam}`, "POST",
        {old_prefix: previousPath, new_prefix: published.path, locale: saved.locale},
      ).then(res => {
        if (res.items?.length) {
          setPrefixRename(res);
          setPrefixRenameDone("");
        } else {
          setPrefixRename(null);
        }
      }, () => undefined);
    }
    return published;
  };
  const runPrefixRename = async () => {
    if (!prefixRename || !article || prefixRenameBusy) return;
    setPrefixRenameBusy(true);
    try {
      const gardenParam = article.garden_id ? `?garden_id=${encodeURIComponent(article.garden_id)}` : "";
      const res = await api<{renamed_count: number; new_prefix: string}>(
        `/routes/rename-prefix${gardenParam}`, "POST",
        {old_prefix: prefixRename.old_prefix, new_prefix: prefixRename.new_prefix, locale: article.locale},
      );
      setPrefixRename(null);
      setPrefixRenameDone(t("Moved {count} descendant page(s) to {next}.")
        .replace("{count}", String(res.renamed_count))
        .replace("{next}", res.new_prefix));
    } catch (error) {
      reportProblem(errorText(error));
    } finally {
      setPrefixRenameBusy(false);
    }
  };
  const issuePreviewFor = async (saved: Article) => {
    const theme = previewTheme ? {id:previewTheme.id.trim(), version:previewTheme.version.trim()} : undefined;
    const link = await api<PreviewLink>(`/content/${saved.content_id}/previews`, "POST", {revision:saved.draft_revision, theme});
    const issued = {...link, url:previewURL(link.url), revision:saved.draft_revision, theme};
    previewChanges.dispatchEvent(new Event("created"));
    setPreviews(current => [...current, issued]);
    setPreview(link.id);
    return issued;
  };
  const liveURLFor = (published: Article) => {
    if (published.visibility !== "public") return undefined;
    if (published.public_url && /^https?:\/\//i.test(published.public_url)) return published.public_url;
    return publicURLDisplay(session.public_origin, published.path, siteLanguagesForGarden(session, published.garden_id));
  };
  const perform = async (request: () => Promise<Article>, success: ArticleMessage, reload: boolean, preservePublication = reload,
    revision?: string, after?: "publish" | "preview") => {
    let saved: Article | undefined;
    setBusy(true); setProblem(undefined); setMessage(undefined); setLinkCopied(false);
    try {
      const updated = await request();
      if (reload) recovery.clearSaved();
      accept(updated, reload, preservePublication);
      if (reload && parentPageDirty) {
        saved = updated;
        await syncParentPage(updated);
      }
      if (after === "publish") {
        saved = updated;
        const published = await publishRevision(saved);
        accept(published, false);
        setMessage({text: "Publication updated.", eventID: published.publication_event_id, dropped: saved.dropped_term_ids, liveURL: liveURLFor(published)});
      } else if (after === "preview") {
        saved = updated;
        const issued = await issuePreviewFor(saved);
        setMessage({text: success, dropped: saved.dropped_term_ids, previewURL: issued.url});
      } else {
        setMessage({text: success, eventID: updated.publication_event_id, revision, dropped: updated.dropped_term_ids,
          liveURL: success === "Publication updated." ? liveURLFor(updated) : undefined});
      }
      return true;
    } catch (error) {
      if (error instanceof PublicationCanceled) {
        if (saved) setMessage({text: "Draft saved.", dropped: saved.dropped_term_ids});
        return false;
      }
      reportProblem(errorText(error), saved ? "Draft saved." : undefined);
      if (error instanceof APIError && error.status === 412 && recoveryBase) {
        try {
          await refreshConflict(saved);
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
  const save = (event?: FormEvent, after?: "publish" | "preview") => {
    event?.preventDefault();
    if (saveBlocked) return;
    if (article && !dirty && parentPageDirty && !after) {
      setBusy(true); setProblem(undefined); setMessage(undefined);
      void syncParentPage(article).then(
        () => setMessage({text: "Parent page updated."}),
        error => reportProblem(errorText(error)),
      ).finally(() => setBusy(false));
      return;
    }
    let body: unknown;
    let values: unknown;
    if (!sideFieldsValid()) return;
    try { body = parseJSON(bodyless ? withoutBlocks(draft.body) : draft.body); values = parseJSON(draft.values); }
    catch (error) { reportProblem(errorText(error), "Check the article JSON."); return; }
    const bodyProblem = blockEditorProblem(body, savedOpaque);
    if (bodyProblem) {reportProblem(bodyProblem); return;}
    if (!Array.isArray(values)) { reportProblem("Custom field values must be an array."); return; }
    // Design of a removed block or module row leaves with it.
    body = pruneDesign(body, new Set(values.flatMap(value => typeof value?.row_id === "string" ? [value.row_id] : [])));
    const moduleOverrides = Object.fromEntries((moduleFields.items ?? [])
      .filter(({id}) => Object.hasOwn(overrideEdits, id))
      .map(({id}) => [id, overrideEdits[id] === "" ? null : Number(overrideEdits[id])]));
    const changes = {title: draft.title, slug: draft.slug, body, values, term_ids: draft.termIDs ? draft.termIDs.split(",") : [],
      module_overrides: Object.keys(moduleOverrides).length ? moduleOverrides : undefined,
      featured_image_version_id: draft.featuredImage !== baseline.featuredImage ? draft.featuredImage || null : undefined};
    if (article) {
      if (outstandingProposal && !window.confirm(t("Still to review from the external proposal: {parts}. Saving now makes these changes unavailable. Save anyway or cancel to return to review.")
        .replace("{parts}", outstandingProposal))) {
        const review = document.querySelector<HTMLDetailsElement>("#external-editorial-review");
        if (review) {
          review.open = true;
          review.querySelector("summary")?.focus();
          review.scrollIntoView({block:"center"});
        }
        return;
      }
      const layoutKey = draft.layoutKey !== baseline.layoutKey ? draft.layoutKey : undefined;
      void perform(() => api(`/content/${article.content_id}`, "PUT", {...changes, layout_key: layoutKey}, article.version), "Draft saved.", true, true, undefined, after);
    } else if (source) {
      const allowed = new Set(schemaFields.map(field => field.id));
      const incompatible = values.findIndex(value => !allowed.has(value?.field_id));
      if (incompatible >= 0) {
        reportProblem(String(incompatible + 1), "Only translated fields can be submitted. Check custom field JSON entry");
        return;
      }
      void perform(() => api(`/content/${source.content_id}/translations`, "POST",
        {...changes, locale:draft.locale, source_revision:source.draft_revision}, source.version),
        "Translation draft created.", true, true, undefined, after);
    } else {
      void perform(() => api("/content", "POST", {...changes, ...(newItem.garden && !newItem.garden.main ? {garden_id: newItem.garden.garden_id} : {}), type_id: selectedTypeID, locale: draft.locale, layout_key: draft.layoutKey}), "Draft created.", true, true, undefined, after);
    }
  };
  /** Field groups in the sidebar sit outside the draft form: check their controls before saving. */
  const sideFieldsValid = () => {
    const controls = document.querySelectorAll<HTMLInputElement | HTMLSelectElement | HTMLTextAreaElement>(
      ".ps-document-sidebar .ps-fields-box input, .ps-document-sidebar .ps-fields-box select, .ps-document-sidebar .ps-fields-box textarea");
    const invalid = Array.from(controls).find(control => !control.validity.valid);
    if (!invalid) return true;
    // A closed repeater row or module around the control opens first.
    revealRow(invalid);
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
    if (saveBlocked || !canPublishArticle) return;
    if (!article || dirty || parentPageDirty) {
      const form = document.getElementById("article-draft-form");
      if (canEditArticle && form instanceof HTMLFormElement && form.reportValidity()) save(event, "publish");
      return;
    }
    void perform(() => publishRevision(article), "Publication updated.", false);
  };
  const duplicateCurrent = async () => {
    if (!article || locked || dirty) return;
    setBusy(true); setProblem(undefined); setMessage(undefined);
    try {
      const copy = await duplicateArticle(article.content_id);
      onOpen(copy.content_id);
    } catch (error) {
      reportProblem(errorText(error));
    } finally {
      setBusy(false);
    }
  };
  const changeVisibility = () => {
    if (!article?.published_revision || !article.path || publishBlocked || visibility === article.visibility) return;
    void perform(() => api(`/content/${article.content_id}/publication`, "POST",
      {revision: article.published_revision, path: article.path, visibility}, article.version), "Publication updated.", false, true);
  };
  const [launch, setLaunch] = useState<{schedule: Schedule; article: Article}>();
  const withdrawNow = (target: Article, choice?: {expected_generation: number; cancel_schedule: boolean}) => {
    setLaunch(undefined);
    void perform(() => api(`/content/${target.content_id}/publication`, "DELETE", choice, target.version), "Publication withdrawn.", false);
  };
  const withdraw = async () => {
    if (!article) return;
    setBusy(true);
    try {
      const schedule = await readSchedule(article.content_id);
      if (schedule?.state === "pending" && schedule.action === "publish") {
        setLaunch({schedule, article});
        return;
      }
    } catch (error) {
      reportProblem(errorText(error));
      return;
    } finally { setBusy(false); }
    if (window.confirm(t("Withdraw the current publication? Its draft history will remain available."))) withdrawNow(article);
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
    if (!article || !canTrash(session) || locked || unsaved ||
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
    if (!session.can_preview || locked || pendingBodySource || (theme && (!theme.id || !theme.version))) return;
    if (!article || dirty) {
      if (!canEditArticle || (!article && !types.length) || saveBlocked) return;
      const form = document.getElementById("article-draft-form");
      if (form instanceof HTMLFormElement && form.reportValidity()) save(undefined, "preview");
      return;
    }
    setBusy(true); setProblem(undefined); setMessage(undefined);
    setPreview(null); setPreviewProblem("");
    try {
      await issuePreviewFor(article);
    } catch (error) { setPreviewProblem(errorText(error)); }
    finally { setBusy(false); }
  };
  const revokeArticlePreview = async (id: string) => {
    if (!article || locked) return;
    setBusy(true); setPreviewProblem("");
    try {
      await revokePreview(`/content/${article.content_id}/previews`, id);
      setPreviews(current => current.filter(link => link.id !== id));
    } catch (error) { setPreviewProblem(errorText(error)); }
    finally { setBusy(false); }
  };
  const changePreviewTheme = (theme: PreviewTheme | null) => {
    setPreviewTheme(theme);
    setPreview(null);
    setPreviewProblem("");
  };
  const type = types.find(item => item.type_id === (article?.type_id ?? selectedTypeID));
  const reusableSection = isReusableSectionType(type);
  const [pendingReview, setPendingReview] = useState<{revision: number; reviewer_username?: string}>();
  const [reviewCheck, setReviewCheck] = useState(0);
  const [openReviewSignal, setOpenReviewSignal] = useState(0);
  useEffect(() => {
    if (!article || reusableSection) { setPendingReview(undefined); return; }
    const controller = new AbortController();
    api<{items?: {revision: number; state: string; reviewer_username?: string}[]}>(`/content/${article.content_id}/reviews`, "GET", undefined, undefined, controller.signal)
      .then(page => {
        if (controller.signal.aborted) return;
        const match = (page.items ?? []).find(item => String(item.revision) === String(article.draft_revision) && item.state === "pending");
        setPendingReview(match ? {revision: match.revision, reviewer_username: match.reviewer_username} : undefined);
      }, () => {
        if (!controller.signal.aborted) setPendingReview(undefined);
      });
    return () => controller.abort();
  }, [article?.content_id, article?.draft_revision, reusableSection, reviewCheck]);
  const bodyTools = !(type?.settings?.supports && !type.settings.supports.includes("editor"));
  const compose = !article && !source && !awaitsGarden && !reusableSection && bodyTools && canEditArticle && session.ai_composition && selectedTypeID;
  const suggestText = article && bodyTools && canEditArticle && session.ai_assistance;
  const insertText = article && !reusableSection && bodyTools && canEditArticle && session.ai_insertions;
  const findImage = article && !reusableSection && bodyTools && canEditArticle && session.ai_media_suggestions;
  const generateImage = article && !reusableSection && bodyTools && can(session, "media") && canEditArticle && session.ai_image_generation;
  const layoutName = (key = "") => key
    ? layouts?.find(layout => layout.key === key)?.label ?? (layouts ? t("{key} (unavailable)").replace("{key}", () => key) : key)
    : t("Theme default");
  const problemDetail = (detail: string) => Object.hasOwn(articleMessages, detail)
    ? t(detail as ArticleMessage) : <span lang="en">{detail}</span>;
  const showFields = !!schema && schemaFields.length > 0;
  const groups = showFields ? fieldGroups(schemaFields, schema?.definition.groups) : [];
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
  // is hidden and the article saves its body without blocks.
  const supports = type?.settings?.supports;
  const supported = (box: "editor" | "featured_image" | "categories" | "tags" | "seo" | "discussion") => !supports || supports.includes(box);
  const shareArticle = article && !reusableSection && account && session.external_editorial && (bodyTools || supported("featured_image"));
  const bodyless = !supported("editor") && !reusableSection;
  const labels = useAdminPatternLabels();
  const e = useMessages(editorMessages);
  const tx = useMessages(taxonomyMessages);
  const tg = useMessages(gardensMessages);
  // Whoever edits SEO edits all SEO fields; an author without seo sees them read-only, and the
  // server refuses a save that changes them.
  const editsSEO = canEditSEOArticle;
  const seo = useSEOBox({draft, defaults:session.seo_preview, typeKey:type?.key, articleID:article?.content_id, path:article?.path, origin:session.public_origin,
    disabled:!editsSEO || locked, readOnlySEO:canEditArticle && !canEditSEOArticle,
    focusEditable:(article ? (article.can_edit_seo ?? can(session, "seo")) : can(session, "seo")) && !locked, sectionOnly:reusableSection,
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
  const editableAcrossLocales = can(session, "content") && !session.locale;
  const documentBox: ColumnBox = {id:"document", title:t("Document settings"), className:"ps-document-settings", render:() => <>
    {choosesGarden && <div className="ps-form-row">
      <label>{tg("Garden")}<GardenSelect item={newItem} form="article-draft-form" disabled={!canEditArticle || locked}/></label>
    </div>}
    {!article && <div className="ps-form-row">
      <label>{t("Content type")}<select form="article-draft-form" aria-label={t("Content type")} required value={selectedTypeID} onChange={event => {
        moduleFields.retry();
        setTypeID(event.target.value);
        setOverrideEdits({});
      }} disabled={!canEditArticle || locked || !!translationSource}>
        <option value="" disabled>{t("Select a type")}</option>{types.map(type => <option value={type.type_id} key={type.type_id}>{typeDisambiguatedLabel(type.label, type, types)}</option>)}
      </select></label>
    </div>}
    {(article || !translationSource) && <>
      <label>{t("Article layout")}<select form="article-draft-form" aria-label={t("Article layout")} value={draft.layoutKey} onChange={event => set("layoutKey", event.target.value)}
        disabled={!canEditArticle || locked || !layouts}>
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
    {canEditParentPage && pageTree && <div className="ps-form-row">
      <label>{t("Parent page")}<select form="article-draft-form" aria-label={t("Parent page")} value={parentPage}
        onChange={event => { setParentPage(event.target.value); setParentPageTouched(true); }}
        disabled={!canEditArticle || locked}>
        <option value="">{t("Outside page tree")}</option>
        <option value="__root__">{t("Top-level page")}</option>
        {parentPageChoices.map(choice => <option key={choice.id} value={choice.id}>{choice.label}</option>)}
      </select></label>
    </div>}
  </>};
  const languageBox: ColumnBox = {id:"language", title:t("Language"), className:"ps-language-box", render:() => <>
    {!article && source && group === null && <p role="alert">{e("Could not load translations.")}</p>}
    {!article ? <label>{t("Locale")}<SiteLanguageSelect form="article-draft-form" required
      anyLabel={source ? e("Choose a language") : undefined} excluded={group?.taken}
      value={source && occupied ? "" : draft.locale} onChange={locale => {
      setDraft(previous => ({...previous, locale, termIDs: ""}));
    }} disabled={!canEditArticle || locked || !!session.locale || (!!source && !group)}/></label> : <p>{languageLabel(article.locale, deskLocale)}</p>}
    {article && <Translations article={article} editableAcrossLocales={editableAcrossLocales}
      hasSharedFields={Boolean(schema?.definition.fields?.some(field => field.translation_policy === "shared"))}
      disabled={saveBlocked || dirty} canCreate={!!group} open={onOpen} create={()=>onTranslate(article)}
      adopt={editionID => void perform(() => api(`/content/${article.content_id}/shared-editions`, "POST",
        {edition_id:editionID}, article.version), "Shared edition adopted in this draft.", true)}/>}
  </>};
  // Keep incomplete free-text language tags in the draft until they can select a vocabulary.
  const termLocale = article || session.locale || canonicalLocale(draft.locale) ? draft.locale : "";
  const articleGarden = session.gardens?.find(garden => garden.garden_id === gardenID);
  const termProps = {canCreate: articleGarden ? !!articleGarden.manages_terms : can(session, "taxonomy"), locale: termLocale, value: draft.termIDs,
    disabled: !termLocale || !canEditArticle || locked, limit: session.max_terms_per_revision, onBusy: setTermsBusy,
    change: (value: string) => set("termIDs", value)};
  const hiddenRichFields = useMemo(() => new Set(article?.hidden_rich_text_fields?.map(field => field.value_id) ?? []), [article?.hidden_rich_text_fields]);
  const fieldBoxes: (ColumnBox & {position: FieldGroup["position"]})[] = groups.map((group, index) => ({id:fieldGroupBoxID(group),
    title:group.title ?? t("Custom fields"), position:group.position, anchor:`field-group-${group.key}`, seamless:group.seamless,
    className:`ps-fields-box${group.labelsLeft ? " ps-fields-labels-left" : ""}`,
    render:() => <FieldsEditor referenceScope={referenceScope} locale={draft.locale} focusAnchor={index === 0 ? fieldsAnchor : undefined}
      fields={group.fields} boxTitle={group.title} rowDesign={rowDesign} hiddenRichFields={hiddenRichFields}
      document={draft.values} disabled={!canEditArticle || locked} update={value=>set("values",value)}
      renderRowPreview={session.can_preview ? rowID => <FlexibleRowPreview key={rowID} rowID={rowID}
        contentID={article?.content_id} revision={article?.draft_revision} dirty={dirty} locked={saveBlocked}
        canListThemes={!!session.can_list_theme_releases}/> : undefined}/>}));
  const sideBoxes: ColumnBox[] = [
    {id:"publish", title:t("Publish"), anchor:"publication-box", className:"ps-publish-box", render:() => <PublishBox article={article}
      publicOrigin={session.public_origin} canEdit={canEditArticle} canPublish={canPublishArticle} canTrash={canTrash(session)} section={reusableSection}
      dirty={dirty || parentPageDirty} unsaved={unsaved || parentPageDirty} locked={locked} saveBlocked={saveBlocked} publishBlocked={publishBlocked || parentPageDirty} canCreate={types.length > 0}
      previewBlocked={locked || pendingBodySource || (!!previewTheme && (!previewTheme.id.trim() || !previewTheme.version.trim())) || ((!article || dirty) && (!canEditArticle || (!article && !types.length) || saveBlocked))}
      canPreview={!!session.can_preview} previews={previews} currentPreview={preview} onRevokePreview={revokeArticlePreview}
      previewProblem={previewProblem ? problemDetail(previewProblem) : undefined} onPreview={() => void createPreview()}
      previewOptions={<>
        {article && <PreviewGrants key={article.content_id} contentID={article.content_id}/>}
        <label className="ps-checkbox"><input type="checkbox" checked={!!previewTheme} disabled={locked} onChange={event =>
          changePreviewTheme(event.target.checked ? {id:"", version:""} : null)}/> {t("Preview an installed theme")}</label>
        {previewTheme && <PreviewThemePicker theme={previewTheme} change={changePreviewTheme}
          disabled={locked} canList={!!session.can_list_theme_releases}/>}
      </>}
      path={path} setPath={next => { setPathTouched(true); setPath(next); }}
      visibility={visibility} setVisibility={next => { setVisibility(next); if (next !== "private") setInitialPassword(""); }}
      initialPassword={initialPassword} setInitialPassword={setInitialPassword}
      onPublish={publish} onChangeVisibility={changeVisibility} onWithdraw={withdraw}
      suggestedPath={currentSuggestedPath}
      onTrash={() => void moveToTrash()} onBrowseRevisions={() => revealInBox(boxes, "revisions", "article-revisions-box", true)}
      password={article && article.visibility === "private" && !!article.published_revision ? <ArticlePassword key={`${article.content_id}:${article.generation}`} article={article} publicOrigin={session.public_origin}
          disabled={locked} refresh={async () => applyLive.current(await api<Article>(`/content/${article.content_id}`), undefined, true)} change={changePublicationPassword}/> : undefined}
      schedule={article && canPublishArticle && !reusableSection ? <Scheduling article={article} path={path} visibility={visibility}
        blocked={publishBlocked} canOpenEvents={can(session, "settings")} onStale={refreshConflict}/> : undefined}
      approval={article && reusableSection ? <SectionApproval key={`section-approval:${article.content_id}:${article.draft_revision}`}
        article={article} allowed={canPublishArticle} blocked={saveBlocked || dirty} multiGarden={(session.gardens?.length ?? 0) > 1}/> : undefined}/>},
    ...(!article ? [documentBox, languageBox] : []),
    ...(!awaitsGarden && supported("categories") ? [{id:"categories", title:tx("Categories"), className:"ps-taxonomy-box ps-categories-box", render:() =>
      <CategoryBox {...termProps}/>}] : []),
    ...(!awaitsGarden && supported("tags") ? [{id:"tags", title:tx("Tags"), className:"ps-taxonomy-box ps-tags-box", render:() =>
      <TagBox {...termProps}/>}] : []),
    ...(!awaitsGarden && !reusableSection && supported("featured_image") ? [{id:"featured", title:t("Featured image"), className:"ps-featured-box", render:() => <FeaturedImageBox session={session}
      value={draft.featuredImage} media={typeof featuredSummary === "object" ? featuredSummary.media : undefined}
      loading={!!featuredID && featuredSummary === undefined} failed={featured.failed || featuredSummary === "failed"} onRetry={featured.retry}
      locale={draft.locale} disabled={!canEditArticle || locked} onChange={next => set("featuredImage", next)}/>}] : []),
    ...fieldBoxes.filter(box => box.position === "side"),
    ...(article ? [documentBox, languageBox] : []),
  ];
  const advancedBoxes: ColumnBox[] = [
    ...(seo.available && supported("seo") ? [{id:"seo", title:e("SEO"), className:"ps-article-seo", actions:seo.badge, render:() => seo.body}] : []),
    ...(article ? [
      {id:"workflow", title:e("Editorial workflow"), anchor:"article-workflow-box", className:"ps-workflow-box", render:() => <div className="ps-editor-workflow">
        <section className="ps-metabox ps-panel">
          <PublicationSubscription key={article.content_id} articleID={article.content_id}/>
          <ArticleReviews article={article} session={session} blocked={saveBlocked || dirty} initiallyOpen={openReview} openSignal={openReviewSignal} onStale={refreshConflict} onChanged={() => setReviewCheck(count => count + 1)}/>
        </section>
        {moduleOn(session, "quality") && <section className="ps-metabox ps-panel">
          <ArticleQuality key={"quality-findings:"+article.content_id} article={article} canEdit={canEditArticle} blocked={saveBlocked || dirty} initiallyOpen={openQuality}/>
          <QualityPolicy key={"review-policy:"+article.content_id} articleID={article.content_id} editable={canEditArticle && !locked}/>
        </section>}
      </div>},
      {id:"revisions", title:e("Revisions"), anchor:"article-revisions-box", className:"ps-revisions-box", render:() => <History article={article} fields={schema?.definition.fields} blocked={saveBlocked || dirty} canRestore={canEditArticle} layoutName={layoutName} referenceScope={referenceScope}
          restore={revision => void perform(() => api(`/content/${article.content_id}/revisions/${revision}/restore`, "POST", undefined, article.version),
            "Revision {revision} restored as a new draft.", true, true, String(revision))}/>},
      ...(can(session, "discussion") && moduleOn(session, "discussion") && supported("discussion") ? [{id:"discussion", title:e("Discussion"), className:"ps-discussion-box", render:() =>
        <Discussion articleID={article.content_id}/>}] : []),
      {id:"tools", title:t("Article tools"), anchor:"article-tools-box", className:"ps-article-tools", render:() => <div className="ps-article-tools-content">
        <div>
          <ReferenceUsage key={`usage:${article.content_id}`} endpoint={`/content/${article.content_id}/usage`} onOpen={onOpen}
            change={reusableSection && canEditArticle && !dirty && !locked
              ? {kind:"article", id:article.content_id, revision:article.draft_revision} : undefined}/>
          {(can(session, "settings") || can(session, "debug_bar")) && !reusableSection && !article.trashed && article.visibility === "public" && !!article.published_revision &&
            <ArticleDiagnostic canOpenEvents={can(session, "settings")} key={article.content_id} id={article.content_id}/>}
          {can(session, "settings") && !reusableSection && !article.trashed && article.visibility === "public" && !!article.published_revision &&
            <ArticleModuleActions key={`${article.content_id}:${article.published_revision}:${article.generation}`}
              contentID={article.content_id} revision={article.published_revision}/>}
        </div>
        <div>
          <ArticlePromotionLink key={`promotion-link:${article.content_id}`} article={article} disabled={saveBlocked || dirty}/>
          {moduleOn(session, "syndication") && <ArticleSyndication key={`syndication:${article.content_id}`} id={article.content_id} locale={article.locale} disabled={saveBlocked || dirty}
            canEdit={canEditArticle} onChanged={async () => accept(await api<Article>(`/content/${article.content_id}`), true)}/>}
          {canRedirect && <Redirects articleID={article.content_id} version={article.version} locale={article.locale}
            canonicalPath={article.path ?? ""} siteWide={canSiteWide(session, "seo")} blocked={locked} change={changeRedirect} onStale={refreshConflict}
            initialPath={redirectPath} onFinish={onFinishRedirect}/>}
          {redirectPath && !canRedirect && <p className="ps-notice" role="alert">{t("This article is unavailable as a redirect destination. Choose a published article from the 404 report.")}</p>}
        </div>
      </div>},
    ] : []),
    ...(article?.wordpress_attribution ? [{id:"attribution", title:t("WordPress attribution"), className:"ps-attribution-box", render:() => <dl>
      {article.wordpress_attribution?.author_id && <div><dt>{t("Mapped author ID")}</dt><dd>{article.wordpress_attribution.author_id}</dd></div>}
      {article.wordpress_attribution?.published_at && <div><dt>{t("Original publication")}</dt><dd><time dateTime={article.wordpress_attribution.published_at}>{formatDeskDateTime(article.wordpress_attribution.published_at, deskLocale)}</time></dd></div>}
    </dl>}] : []),
    ...(can(session, "settings") || can(session, "debug_bar") ? [{id:"field-data", title:t("Custom field values JSON"), className:"ps-field-data-box", render:() => <>
      <textarea form="article-draft-form" lang={draft.locale || undefined} dir="ltr" aria-label={t("Custom field values JSON")} className="ps-code" value={draft.values}
        onChange={event => set("values", event.target.value)} disabled={!canEditArticle || locked} />
    </>}] : []),
  ];
  return <ItemGardenProvider gardenID={gardenID}><SiteLocalesProvider locales={articleLanguages?.locales}>
  <PresenceContext.Provider value={article && session.live_editing ? {presence: live, userID: session.user_id, placeLabel} : null}>
  <section ref={editorRoot} className="ps-article-editor" aria-labelledby="article-heading">
    {pictures.dialog}
    {launch && <ConfirmDialog title={t("Withdraw the current publication? Its draft history will remain available.")}
      cancelLabel={t("Cancel")} confirmLabel={t("Withdraw and cancel scheduled publication")} tone="danger"
      onCancel={() => setLaunch(undefined)}
      onConfirm={() => withdrawNow(launch.article, {expected_generation:launch.schedule.generation, cancel_schedule:true})}>
      <p>{t("Revision {revision} is scheduled for publication at {time}.")
        .replace("{revision}", String(launch.schedule.revision))
        .replace("{time}", instantLabel(launch.schedule.due_at, launch.schedule.timezone, deskLocale))}</p>
      <button type="button" onClick={() => withdrawNow(launch.article, {expected_generation:launch.schedule.generation, cancel_schedule:false})}>
        {t("Withdraw and keep scheduled publication")}
      </button>
    </ConfirmDialog>}
    <div className="ps-editor-meta">
      <EditorScreenOptions boxes={[...sideBoxes, ...fieldBoxes.filter(box => box.position !== "side"), ...advancedBoxes]} state={boxes}/>
    </div>
    <div className="ps-page-heading ps-editor-heading">
      <div className="ps-editor-heading-actions">
        <h1 id="article-heading">{heading}</h1>
        {article && (can(session, "content") || can(session, "own_content")) && <button type="button" onClick={() => void duplicateCurrent()} disabled={locked || dirty}>{t("Duplicate")}</button>}
        {article && onNew && <button type="button" onClick={onNew} disabled={locked}>{t("New article")}</button>}
      </div>
      <div className="ps-editor-quick-links">
        <PresenceAvatars/>
        {onBrowse && <button type="button" className="ps-quiet ps-editor-browse" onClick={onBrowse}>{t("All articles")}</button>}
        <a className="ps-publish-shortcut" href="#publication-box" onClick={event => {
          event.preventDefault();
          revealInBox(boxes, "publish", "publication-box");
        }}>{t("Publishing settings")}</a>
      </div>
      {!article && source && <p className="ps-muted ps-editor-translation">{authoredTitle(t("Translating “{title}” from {locale} · revision {revision}")
        .replace("{locale}", () => source.locale).replace("{revision}", String(source.draft_revision)), source)}</p>}
      {creatingTranslation && schema && schemaFields.length < (schema.definition.fields?.length ?? 0) &&
        <p className="ps-muted">{t("Only translated fields appear here. Copied fields become editable after creation. Shared fields use the source edition. Excluded fields are omitted.")}</p>}
    </div>
    {article && !canEditArticle && <Notice tone="info">
      <p>{t("Read-only access. You can view this article, but you cannot save changes.")}</p>
    </Notice>}
    {article && pendingReview && <Notice tone="warning">
      <p>{pendingReview.reviewer_username
        ? t("This revision is waiting for editorial review by {reviewer}.").replace("{reviewer}", () => pendingReview.reviewer_username!)
        : t("This revision is waiting for editorial review before publication.")}</p>
      <button type="button" className="rc-button" onClick={() => {
        setOpenReviewSignal(count => count + 1);
        revealInBox(boxes, "workflow", "article-workflow-box", true);
      }}>{t("Open editorial review")}</button>
    </Notice>}
    {problem && <p className="ps-notice" role="alert">{problem.prefix && <>{t(problem.prefix)} </>}
      {problemDetail(problem.detail)}{problem.suffix && <> {t(problem.suffix)}</>}
    </p>}
    {!!message?.dropped?.length && <p className="ps-notice" role="alert">
      {t("The restored draft omits terms no longer available in this language.")} <code>{message.dropped.join(", ")}</code>
    </p>}
    {message && <p className="ps-notice ps-success" role="status"><span>{t(message.text).replace("{revision}", message.revision ?? "")}</span>
      {message.liveURL && <>{" "}<a href={message.liveURL} target="_blank" rel="noreferrer">{t("View live page ↗")}</a>{" "}
        <button type="button" className="ps-link-button" onClick={() => {
          void navigator.clipboard?.writeText(message.liveURL!).then(() => setLinkCopied(true), () => undefined);
        }}>{t(linkCopied ? "Link copied" : "Copy link")}</button></>}
      {message.previewURL && <>{" "}<a href={message.previewURL} target="_blank" rel="noreferrer">{t("Open preview ↗")}</a></>}
      {can(session, "settings") && message.eventID && <> <PublicationEventLink id={message.eventID} label={t("View publication event")}/></>}
    </p>}
    <DraftRecovery copies={recovery.copies} version={recoveryVersion} blocked={unsaved || locked}
      onRecover={copy => void recoverDraft(copy)} onDiscard={recovery.discard} />
    {pendingRecovery && <RecoveryConflicts key={pendingRecovery.copy.id + "/" + pendingRecovery.copy.saved + "/" + pendingRecovery.version}
      conflicts={pendingRecovery.conflicts} revision={pendingRecovery.revision} onCancel={() => setPendingRecovery(undefined)}
      onApply={serverFields => void recoverDraft(pendingRecovery.copy, {version:pendingRecovery.version, serverFields})}/>}
    {dirty && recovery.unavailable && <p className="ps-notice" role="status">{t("Draft recovery storage is unavailable for these edits.")}</p>}
    {conflict && <section className="ps-notice" aria-labelledby="article-conflict">
      <h2 id="article-conflict">{conflictActor ? pt("{name} saved revision {revision} while you were editing", {name: conflictActor, revision: String(conflict.draft_revision)})
        : t("A newer version is available")}</h2>
      {conflictActor && overlaps.length > 0 && <p>{pt("Choose a value where you both changed the same place, then save.")}</p>}
      <p>{authoredTitle(t("The server has draft revision {revision} of “{title}”. Your draft and publication inputs are still here.")
        .replace("{revision}", String(conflict.draft_revision)), conflict)}</p>
      {!article && source ? <div className="ps-actions">
        <a href={deskHref(`articles/${conflict.content_id}`)} target="_blank" rel="noreferrer">{t("Review source article ↗")}</a>
        <button type="button" onClick={() => {
          setRecoveredSource(conflict); setConflict(null); setProblem(undefined);
          setMessage({text: "Current version loaded. Review your edits before saving again."});
        }}>{t("Use this source revision")}</button>
      </div> : overlaps.length > 0 ? <RecoveryConflicts key={String(conflict.version)} concurrent conflicts={overlaps}
        revision={String(conflict.draft_revision)} onCancel={() => setOverlaps([])} onApply={choices => keepEdits(conflict, choices)}/> : <div className="ps-actions">
        <button type="button" onClick={() => keepEdits(conflict)}>{t("Keep my edits")}</button>
        <button type="button" onClick={() => { recovery.clearSaved(); accept(conflict, true); setConflict(null); setProblem(undefined); setMessage({text: "Latest revision loaded."}); }}>{t("Use latest revision")}</button>
      </div>}
    </section>}
    {live.exclusiveHolder && <Notice tone="warning" className="ps-presence-exclusive">
      <p>{pt("{name} is editing this article. Editing is paused until they leave or you take over.", {name: live.exclusiveHolder.name})}</p>
      <TakeOverButton presence={live} path={articlePath} className="rc-button"/>
    </Notice>}
    {live.holdsArticle && <p className="ps-muted ps-presence-holding" role="status">{pt("You are editing this article. Others can read it until you leave.")}</p>}
    {article && session.live_editing && !live.available && <p className="ps-muted ps-presence-offline">{pt("Live updates are unavailable. Saving still checks for newer revisions.")}</p>}
    {missedLive && <p className="ps-notice" role="alert">{pt("Could not refresh the draft. Newer edits may be missing.")}{" "}
      <button type="button" disabled={locked && !conflict} onClick={() => void liveSync(missedLive.event)}>{pt("Retry live update")}</button></p>}
    <Snackbar notice={liveNotice} onDismiss={() => setLiveNotice(null)} dismissLabel={pt("Dismiss")}/>
    {prefixRenameDone && <p className="ps-notice" role="status">{prefixRenameDone}</p>}
    {prefixRename && prefixRename.items.length > 0 && <div className="ps-notice" role="status">
      <p>{t("{count} page(s) stand below {old}. Move them to {next} too?")
        .replace("{count}", String(prefixRename.items.length))
        .replace("{old}", prefixRename.old_prefix)
        .replace("{next}", prefixRename.new_prefix)}</p>
      <ul>
        {prefixRename.items.slice(0, 10).map(item => (
          <li key={item.content_id}><code>{item.current_path}</code> → <code>{item.new_path}</code>{item.conflict ? ` (${item.conflict})` : ""}</li>
        ))}
      </ul>
      <div className="ps-actions">
        <button type="button" className="ps-primary" disabled={prefixRenameBusy || !prefixRename.can_rename} onClick={() => void runPrefixRename()}>{t("Move them too")}</button>
        <button type="button" disabled={prefixRenameBusy} onClick={() => setPrefixRename(null)}>{t("Dismiss")}</button>
      </div>
    </div>}
    <div className="ps-editor-layout">
      <div className="ps-editor-main">
      <form id="article-draft-form" className="ps-edit-form" onSubmit={save} onInvalidCapture={event => { if (revealInvalidField(event.target)) event.preventDefault(); }}>
        <div className="ps-writing-column">
        {article && <LocaleSelector article={article} group={group} canTranslate={editableAcrossLocales} languages={languageChoices(session, gardenID)}
          disabled={saveBlocked || dirty} onOpen={onOpen} onTranslate={locale => onTranslate(article, locale)}/>}
        <div className="ps-article-title">
          <label htmlFor={titleID}>{t("Title")}</label>
          <PresenceScope path="title"><textarea id={titleID} rows={1} placeholder={t("Add a title")} lang={draft.locale || undefined} dir="auto" required value={draft.title}
            onChange={event => {
              const nextTitle = event.target.value.replace(/[\r\n]+/g, " ");
              setDraft(previous => {
                if (!article && !slugTouched) {
                  return {...previous, title: nextTitle, slug: suggestSlugFromTitle(nextTitle)};
                }
                return {...previous, title: nextTitle};
              });
            }}
            onKeyDown={event => {
              if (event.key === "Enter" && !event.nativeEvent.isComposing) {
                event.preventDefault();
                event.currentTarget.form?.querySelector<HTMLElement>(".rich-editor-input[contenteditable=true]")?.focus();
              }
            }}
            disabled={!canEditArticle || locked} maxLength={1024} /></PresenceScope>
        </div>
        <div className="ps-article-permalink">
          <span className="ps-permalink-label">{t("Permalink")}</span>
          {article?.visibility === "public" && publicURL
            ? <a className="ps-permalink-url" href={publicURL} target="_blank" rel="noreferrer">{serverPublicURL ? (() => { try { return decodeURI(serverPublicURL); } catch { return serverPublicURL; } })() : `${session.public_origin}${publicPathDisplay(article.path ?? "", articleLanguages)}`}</a>
            : <span className="ps-permalink-url ps-muted">{session.public_origin}{publicPathDisplay((!article && source ? translationPath(type, draft.locale, draft.slug, session, articleLanguages?.default ?? "en") : path) || `/${draft.locale}/${draft.slug || "…"}`, articleLanguages)}</span>}
          <PresenceScope path="slug"><label className="ps-permalink-slug">{t("Slug")}<input form="article-draft-form" lang={draft.locale || undefined} dir="auto" value={draft.slug} onChange={event => { setSlugTouched(true); set("slug", event.target.value); }} disabled={!canEditArticle || locked} maxLength={512} /></label></PresenceScope>
          {canEditArticle && !locked && draft.title.trim() && <button type="button" className="ps-link-button" onClick={() => {
            const suggested = suggestSlugFromTitle(draft.title);
            if (suggested) { setSlugTouched(true); set("slug", suggested); }
          }}>{t("Suggest from title")}</button>}
        </div>
        {fieldBoxes.some(box => box.position === "after_title") && <PostBoxColumn boxes={fieldBoxes.filter(box => box.position === "after_title")}
          state={boxes} labels={labels.postBox} className="ps-field-group-boxes ps-field-groups-after-title"/>}
        {bodyless ? (showBodylessNotice(bodyless, article, translationSource) ? bodylessNotice : null) : <BlocksEditor value={draft.body} change={value => set("body", value)} disabled={!canEditArticle || locked}
          referenceScope={referenceScope} articleID={article?.content_id} locale={draft.locale} savedOpaque={savedOpaque} session={session}
          onSourceDirty={setPendingBodySource} sectionOnly={reusableSection}
          flexibleRows={reusableSection ? undefined : fieldRows} focusFields={schema && schemaFields.length ? focusFields : undefined}
          post={schema?.definition.namespace === "core" && schema.definition.key === "post"}
          allowSections={types.some(isReusableSectionType)}
          defaultEditor={editorMode(type?.settings?.editor)} rememberKey={article?.content_id ?? ""} inspectorHost={inspectorHost}
          onCanvasState={state => setCanvas(previous => previous.active === state.active && previous.selected === state.selected ? previous : state)}
          onShowSettings={() => setRevealBlock(count => count + 1)} designCatalog={designCatalog} publicURL={publicURL}/>}
        </div>

        {(compose || shareArticle || suggestText || insertText || findImage || generateImage) && <EditorialTools>
          {({ExternalEditorial, AIComposition, AISuggestions, AIInsertions, AIMediaSuggestions, ArticleImageGeneration}) => <>
            {shareArticle && <ExternalEditorial
              key={`external:${article.content_id}:${article.version}:${account}:${session.role}:${session.locale}`}
              article={article} session={session} draft={draft} disabled={locked} onStagePending={setStagingProposal}
              pendingBodySource={pendingBodySource} onOutstanding={setOutstandingProposal}
              bodyTools={bodyTools} coverTools={supported("featured_image")} seoTools={bodyTools && supported("seo")}
              openArtwork={openArtwork}
              apply={patch => setDraft(previous => ({...previous, ...patch}))}/>}
            {compose && <AIComposition
              scope={{draft_id:newFormID, type_id:selectedTypeID, locale:draft.locale}} session={session} draft={draft} disabled={locked} pendingBodySource={pendingBodySource}
              apply={next => setDraft(previous => ({...previous, title:next.title, body:next.body}))}/>}
            {suggestText && <AISuggestions key={`${article.content_id}:${article.version}:${recoveryAccount(session)}:${session.role}:${session.locale}`}
              article={article} session={session} draft={draft} disabled={locked} pendingBodySource={pendingBodySource}
              apply={next => setDraft(previous => ({...previous, title:next.title, body:next.body}))}/>}
            {insertText && <AIInsertions
              key={`insert:${article.content_id}:${article.version}:${recoveryAccount(session)}:${session.role}:${session.locale}`}
              article={article} session={session} body={draft.body} disabled={locked} pendingBodySource={pendingBodySource}
              apply={body=>setDraft(previous=>({...previous,body}))}/>}
            {findImage && <AIMediaSuggestions
              key={`media:${article.content_id}:${article.version}:${recoveryAccount(session)}:${session.role}:${session.locale}`}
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
        {article && canEditArticle && !reusableSection && !bodyless && <ClassicReviewPanel key={`classic:${article.content_id}:${article.version}`}
          article={article} body={draft.body} disabled={locked} apply={value => set("body", value)} session={session}/>}
        {article && canEditArticle && !session.locale && !reusableSection && !bodyless &&
          <ACFBodyReviewPanel key={`acf:${article.content_id}:${article.version}`} article={article} body={draft.body}
            disabled={locked} apply={value => set("body",value)} onStale={refreshConflict}/>}

        {schemaError && <p role="alert" className="ps-notice">{t("Could not load custom fields.")} <span lang="en">{schemaError}</span></p>}
        {fieldBoxes.some(box => box.position === "normal") && <PostBoxColumn boxes={fieldBoxes.filter(box => box.position === "normal")}
          state={boxes} labels={labels.postBox} className="ps-field-group-boxes"/>}
        {canEditArticle && selectedTypeID && <ModuleOverrides catalog={moduleFields} saved={article?.module_overrides} edits={overrideEdits}
          disabled={locked} change={(id, value) => setOverrideEdits(previous => {
            const next = {...previous, [id]: value};
            if (value === String(article?.module_overrides?.[id] ?? "")) delete next[id];
            return next;
          })} />}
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
  </section>
  </PresenceContext.Provider>
  </SiteLocalesProvider></ItemGardenProvider>;
}

function PublicationSubscription({articleID}: {articleID: string}) {
  const t = useMessages(articleMessages);
  const [following, setFollowing] = useState<boolean>();
  const [pending, setPending] = useState(false);
  const [error, setError] = useState("");
  async function update(next?: boolean) {
    setPending(true);
    setError("");
    try {
      const result = await api<{following: boolean}>(`/content/${articleID}/publication-subscription`,
        next === undefined ? "GET" : "PUT", next === undefined ? undefined : {following: next});
      setFollowing(result.following);
    } catch (err) { setError(errorText(err)); }
    finally { setPending(false); }
  }
  return <details onToggle={event => {
    if (event.currentTarget.open && following === undefined && !pending) void update();
  }}>
    <summary>{t("Publication notifications")}</summary>
    <label><input type="checkbox" disabled={pending || following === undefined} checked={following ?? false}
      onChange={event => void update(event.target.checked)}/> {t("Follow this article")}</label>
    <p className="ps-muted">{t("Enable Publications in your profile to receive email about articles you follow.")}</p>
    {error && <p role="alert">{error}</p>}
  </details>;
}
