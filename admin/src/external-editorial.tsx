import {useCallback, useEffect, useMemo, useRef, useState} from "react";
import {api, APIError, errorText, writeJSON, can} from "./api";
import type {Article, MediaVersion, Session} from "./api";
import {applyInsertions, captureInsertionBoundary, prepareInsertionBody, readInsertionProposal} from "./ai-insertion-values";
import {applySuggestion, matchingSuggestionField, readSuggestionChanges, suggestionFields} from "./ai-suggestion-values";
import {recoveryAccount} from "./draft-recovery-store";
import {MediaPreview} from "./media-preview";
import {usePhraseReview} from "./ai-phrase-review";
import {useDeskLanguage, useMessages} from "./desk-language";
import {externalEditorialMessages, isExternalEditorialMessage} from "./external-editorial-messages";
import type {ExternalEditorialMessage} from "./external-editorial-messages";

const sharing = [
  ["share_text", "Saved title and paragraph excerpts"],
  ["share_seo", "Saved search description"],
  ["share_media", "Eligible cover images from the library"],
  ["share_artwork", "Allow the client to propose an artwork brief"],
] as const;
const proposals = {
  paragraph: {
    region: "Proposed paragraph",
    heading: "Paragraph",
    use: "Use proposed paragraph",
    dismiss: "Dismiss proposed paragraph",
    staged: "Proposed paragraph staged. Use Save draft to keep it.",
  },
  seo_description: {
    region: "Proposed search description",
    heading: "Search description",
    use: "Use proposed search description",
    dismiss: "Dismiss proposed search description",
    staged: "Proposed search description staged. Use Save draft to keep it.",
  },
  featured_image_version_id: {
    region: "Proposed cover image",
    heading: "Cover image",
    use: "Use proposed cover image",
    dismiss: "Dismiss proposed cover image",
    staged: "Proposed cover image staged. Use Save draft to keep it.",
  },
} as const satisfies Record<string, Record<string, ExternalEditorialMessage>>;
type Scope = Record<"share_text" | "share_seo" | "share_media", boolean> & {share_artwork?: boolean};
type Part = keyof typeof proposals;
const proposalParts = Object.keys(proposals) as Part[];
interface ArtworkBrief {brief: string; placement: "featured" | "inline";}
export interface ApprovedArtwork {id: string; placement: ArtworkBrief["placement"];}
type Proposal = Partial<Record<Part, string>> & {artwork_brief?: ArtworkBrief};
interface Grant extends Scope {id: string; content_id: string; version: number; revision: number; expires_at: string; active: boolean;}
interface Review {grant: Grant | null; proposal: Proposal | null; cover_unavailable?: boolean; artwork_decision?: "" | "approved" | "dismissed";}
interface Draft {title: string; body: string; featuredImage: string;}
interface Decisions {id: string; parts: Part[];}
interface Props {bodyTools: boolean; coverTools: boolean; seoTools: boolean; article: Article; session: Session; draft: Draft; disabled: boolean; apply: (patch: Partial<Draft>) => void;
  openArtwork: (artwork: ApprovedArtwork) => void; onStagePending: (pending: boolean) => void;
  pendingBodySource: boolean; onOutstanding: (parts: string) => void;}

const emptyScope: Scope = {share_text:false, share_seo:false, share_media:false};
const uuid = /^[a-f0-9]{8}(?:-[a-f0-9]{4}){3}-[a-f0-9]{12}$/i;
const canReviewArtwork = (session: Session) => can(session, "content") && can(session, "media");
const canGenerateArtwork = (session: Session) => canReviewArtwork(session) && session.ai_image_generation === true;
const versionMatches = (article: Article, grant: Grant) => article.content_id === grant.content_id &&
  String(article.version) === String(grant.version) && String(article.draft_revision) === String(grant.revision);

function coverPreviewPath(contentID: string, connectionID: string, versionID: string): `/content/${string}` | undefined {
  if (![contentID, connectionID, versionID].every(id => uuid.test(id))) return;
  return `/content/${contentID}/external-editorial/${connectionID}/covers/${versionID}/preview`;
}

async function availableCover(id: string, signal: AbortSignal) {
  const candidates = await api<{items: MediaVersion[]}>(`/media/selections/summaries?ids=${encodeURIComponent(id)}`, "GET", undefined, undefined, signal);
  return candidates?.items?.find(item => item.version_id === id && item.featured_rendition && item.editorial &&
    ["image/jpeg", "image/png", "image/gif", "image/webp", "image/avif"].includes(item.detected_type));
}

function withoutCover(review: Review): Review {
  const {paragraph, seo_description, artwork_brief} = review.proposal ?? {};
  return {...review, cover_unavailable:true,
    proposal:paragraph === undefined && seo_description === undefined && artwork_brief === undefined ? null : {paragraph, seo_description, artwork_brief}};
}

export function ExternalEditorial(props: Props) {
  const t = useMessages(externalEditorialMessages);
  const [opened, setOpened] = useState(false);
  const [decisions, setDecisions] = useState<Decisions>();
  const decide = (id: string, part: Part) => setDecisions(previous =>
    ({id, parts:[...(previous?.id === id ? previous.parts : []), part]}));
  useEffect(() => () => props.onOutstanding(""), [props.onOutstanding]);
  return <details id="external-editorial-review" onToggle={event => setOpened(event.currentTarget.open)}>
    <summary>{t("External editorial client")}</summary>
    {opened && <ExternalEditorialReview {...props} decisions={decisions} decide={decide}/>}
  </details>;
}

function ExternalEditorialReview({article, session, draft, disabled, apply, openArtwork, onStagePending, pendingBodySource, onOutstanding,
  bodyTools, coverTools, seoTools, decisions, decide}: Props & {decisions?: Decisions; decide: (id: string, part: Part) => void}) {
  const {locale} = useDeskLanguage();
  const t = useMessages(externalEditorialMessages);
  const path = `/content/${article.content_id}/external-editorial`;
  const [scope, setScope] = useState(emptyScope);
  const [review, setReview] = useState<Review>();
  const [token, setToken] = useState("");
  const [media, setMedia] = useState<MediaVersion>();
  const [preview, setPreview] = useState<string>();
  const [problem, setProblem] = useState("");
  const [status, setStatus] = useState<ExternalEditorialMessage | "">("");
  const [activity, setActivity] = useState<"review" | "stage">();
  const busy = activity !== undefined;
  const [savedChanged, setSavedChanged] = useState(false);
  const [artworkNeedsRefresh, setArtworkNeedsRefresh] = useState(false);
  const request = useRef<{controller: AbortController; stage: boolean} | undefined>(undefined);
  const live = useRef({draft, disabled, apply, pendingBodySource});
  live.current = {draft, disabled, apply, pendingBodySource};
  const grant = review?.grant;
  const proposal = review?.proposal;
  const artwork = bodyTools && coverTools ? proposal?.artwork_brief : undefined;
  const discard = !!proposal || !!review?.cover_unavailable;
  const supported = {paragraph:bodyTools, seo_description:seoTools, featured_image_version_id:coverTools};
  const expiry = Date.parse(grant?.expires_at ?? "");
  const [expired, setExpired] = useState(false);
  useEffect(() => {
    if (!Number.isFinite(expiry)) return;
    setExpired(Date.now() >= expiry);
    const timer = setTimeout(() => {setExpired(true); setToken("");}, Math.max(0, expiry - Date.now()));
    return () => clearTimeout(timer);
  }, [expiry]);
  const abortRequest = useCallback(() => {
    const active = request.current;
    if (!active) return;
    request.current = undefined;
    active.controller.abort();
    if (active.stage) onStagePending(false);
  }, [onStagePending]);
  useEffect(() => {
    if (disabled) {
      setActivity(undefined);
      setToken("");
    }
    return abortRequest;
  }, [disabled, abortRequest]);

  const savedSEO = useMemo(() => suggestionFields({title:article.title, body:writeJSON(article.body, true)})
    .find(field => field.field === "seo_description"), [article]);
  const seoChanged = proposal?.seo_description !== undefined && (!savedSEO || !matchingSuggestionField(draft, savedSEO));
  const coverChanged = draft.featuredImage !== (article.featured_image_version_id ?? "");
  const paragraphStaged = useMemo(() => {
    if (!proposal?.paragraph || !grant) return false;
    try { return prepareInsertionBody(draft.body).ids.has(grant.id.toLowerCase()); }
    catch { return false; }
  }, [grant, proposal?.paragraph, draft.body]);
  const stale = savedChanged || (!!grant && !versionMatches(article, grant));
  const usable = !!grant?.active && !expired && !stale;
  const phraseReview = usePhraseReview(usable ? grant.id : undefined, article.locale);
  const reviewedParts = proposalParts.filter(part => supported[part] && proposal?.[part] !== undefined &&
    !(decisions?.id === grant?.id && decisions?.parts.includes(part)));
  const outstanding = reviewedParts.map(part => t(proposals[part].heading));
  if (artwork && !review?.artwork_decision) outstanding.push(t("Artwork brief"));
  const remaining = usable ? outstanding.join(", ") : "";
  useEffect(() => {
    if (review !== undefined) onOutstanding(remaining);
  }, [review, remaining, onOutstanding]);
  const cover = media?.version_id === proposal?.featured_image_version_id ? media : undefined;
  const previewPath = usable && grant && cover ? coverPreviewPath(article.content_id, grant.id, cover.version_id) : undefined;

  const run = async (action: (signal: AbortSignal, current: Session) => Promise<void>, stage = false) => {
    if (live.current.disabled || request.current) return;
    const controller = new AbortController();
    const signal = AbortSignal.any([controller.signal, AbortSignal.timeout(12_000)]);
    const active = {controller, stage};
    request.current = active;
    setActivity(stage ? "stage" : "review");
    if (stage) onStagePending(true);
    setProblem("");
    setStatus("");
    try {
      const current = await api<Session>("/session", "GET", undefined, undefined, signal);
      signal.throwIfAborted();
      if (!can(current, "content") || !current.external_editorial || recoveryAccount(current) !== recoveryAccount(session) ||
          current.role !== session.role || current.locale !== session.locale ||
          (current.locale && current.locale !== article.locale)) {
        setToken("");
        setReview(undefined);
        throw new Error("Your editing session changed. Reopen the article to continue.");
      }
      await action(signal, current);
    } catch (error) {
      if (!controller.signal.aborted) setProblem(errorText(error));
    } finally {
      if (request.current === active) {
        request.current = undefined;
        setActivity(undefined);
        if (stage) onStagePending(false);
      }
    }
  };

  const readReview = async (signal: AbortSignal) => {
    setPreview(undefined);
    const next = await api<Review>(path, "GET", undefined, undefined, signal);
    signal.throwIfAborted();
    if (next.grant?.id !== grant?.id || !next.grant?.active) setToken("");
    setMedia(undefined);
    if (coverTools && next.proposal?.featured_image_version_id && next.grant?.active && versionMatches(article, next.grant)) {
      const image = await availableCover(next.proposal.featured_image_version_id, signal);
      signal.throwIfAborted();
      setMedia(image);
      setReview(image ? next : withoutCover(next));
    } else {
      setReview(next);
    }
    setArtworkNeedsRefresh(false);
    return next;
  };
  const refresh = () => void run(async signal => {await readReview(signal);});
  useEffect(refresh, []);

  const issue = () => void run(async (signal, current) => {
    if (scope.share_artwork && !canGenerateArtwork(current)) throw new Error("Your account can no longer share artwork access.");
    setPreview(undefined);
    setToken("");
    const access = grant ? {...scope, expected_id:grant.id, discard_proposal:discard} : scope;
    const result = await api<Review & {token: string}>(path, "POST", access, article.version, signal).catch(async error => {
      if (error instanceof APIError && error.status === 409) await readReview(signal);
      throw error;
    });
    signal.throwIfAborted();
    setReview({grant:result.grant, proposal:result.proposal});
    setToken(result.token);
    setScope(emptyScope);
    setMedia(undefined);
    setArtworkNeedsRefresh(false);
  });

  const revoke = () => grant && void run(async signal => {
    setPreview(undefined);
    await api(`${path}?id=${encodeURIComponent(grant.id)}`, "DELETE", undefined, undefined, signal);
    signal.throwIfAborted();
    setReview({grant:null, proposal:null});
    setToken("");
    setMedia(undefined);
    setStatus("External access revoked.");
  });

  const showArtwork = () => {
    if (grant && artwork && uuid.test(grant.id) && (artwork.placement === "featured" || artwork.placement === "inline")) {
      openArtwork({id:grant.id, placement:artwork.placement});
    }
  };
  const decideArtwork = (decision: "approve" | "dismiss") => {
    if (!grant || !artwork || !usable || review?.artwork_decision || artworkNeedsRefresh || !uuid.test(grant.id)) return;
    void run(async (signal, current) => {
      if (!canReviewArtwork(current) || (decision === "approve" && !canGenerateArtwork(current))) {
        throw new Error(decision === "approve" ? "Image generation is unavailable for this account." : "Your account can no longer dismiss artwork proposals.");
      }
      try {
        const receipt = await api<{id: string} | null>(`${path}/${grant.id}/artwork/${decision}`, "POST", {}, article.version, signal);
        signal.throwIfAborted();
        if (decision === "approve" && receipt?.id !== grant.id) {
          throw new Error("The artwork receipt does not match the proposal. Refresh the proposal to check its decision.");
        }
        setReview(previous => previous && {...previous, artwork_decision:decision === "approve" ? "approved" : "dismissed"});
        if (decision === "approve") showArtwork();
      } catch (error) {
        // Either tab may have decided the request while this response was in flight.
        // Read the decision before enabling either action again.
        setArtworkNeedsRefresh(true);
        if (!signal.aborted) {
          const latest = await readReview(signal).catch(() => undefined);
          if (latest?.grant?.id === grant.id && latest.artwork_decision) return;
        }
        throw error;
      }
    });
  };
  const stage = (part: Part) => {
    const value = proposal?.[part];
    if (part !== "featured_image_version_id" && live.current.pendingBodySource) return;
    if (!supported[part] || value === undefined || !review || !grant || !usable) return;
    void run(async signal => {
      if (part === "featured_image_version_id" && !await availableCover(value, signal)) {
        signal.throwIfAborted();
        setMedia(undefined);
        setPreview(undefined);
        setReview(withoutCover(review));
        return;
      }
      const saved = await api<Article>(`/content/${article.content_id}`, "GET", undefined, undefined, signal);
      const latest = await api<Review>(path, "GET", undefined, undefined, signal);
      signal.throwIfAborted();
      if (live.current.disabled) return;
      const versionChanged = !versionMatches(saved, grant);
      if (!versionChanged && part === "featured_image_version_id" && latest.grant?.id === grant.id &&
          latest.grant.active && latest.cover_unavailable) {
        setMedia(undefined);
        setPreview(undefined);
        setReview(latest);
        return;
      }
      if (versionChanged || latest.grant?.id !== grant.id || !latest.grant.active ||
          Date.parse(latest.grant.expires_at) <= Date.now() || latest.proposal?.[part] !== value) {
        setToken("");
        setMedia(undefined);
        setPreview(undefined);
        setSavedChanged(versionChanged);
        setReview(latest);
        throw new Error("The saved draft or external access changed. Reload the article and review the current proposal.");
      }
      if (latest.cover_unavailable) {
        setMedia(undefined);
        setPreview(undefined);
        setReview(latest);
      }
      if (part !== "featured_image_version_id" && live.current.pendingBodySource) return;
      const {draft, apply} = live.current;
      if (part === "paragraph") {
        const body = prepareInsertionBody(draft.body);
        // The immutable proposal's grant ID also identifies its block in draft recovery.
        if (body.ids.has(grant.id.toLowerCase())) throw new Error("This paragraph is already in the working draft.");
        const addition = readInsertionProposal({revision:grant.revision, blocks:[{kind:"paragraph", text:value}]}, grant.revision);
        apply({body:applyInsertions(body, captureInsertionBoundary(body, "end"), addition, [0], () => grant.id)});
      } else if (part === "seo_description") {
        if (!savedSEO) throw new Error("The saved search description is unavailable.");
        const [change] = readSuggestionChanges({revision:grant.revision, changes:[{field:savedSEO.field, value}]}, grant.revision, [savedSEO]);
        apply({body:applySuggestion(draft, savedSEO, change.value).body});
      } else {
        if (draft.featuredImage !== (article.featured_image_version_id ?? "")) throw new Error("The cover image changed in your working draft.");
        apply({featuredImage:value});
      }
      decide(grant.id, part);
      setStatus(proposals[part].staged);
    }, true);
  };

  return <div>
    <p>{t("Choose what an external client may read from this saved draft. Review its proposal here before saving any changes.")}</p>
    <fieldset disabled={disabled || busy}>
      <legend>{t("Share with the external client")}</legend>
      {sharing.filter(([key]) => key === "share_artwork" ? bodyTools && coverTools && canGenerateArtwork(session) :
        key === "share_media" ? coverTools : key === "share_seo" ? seoTools : bodyTools).map(([key, label]) => <label key={key} className="ps-checkbox">
        <input type="checkbox" checked={scope[key] === true} onChange={event => setScope({...scope, [key]:event.target.checked})}/>
        {t(label)}
      </label>)}
    </fieldset>
    <div className="ps-actions">
      <button type="button" disabled={disabled || busy || !review || savedChanged || !Object.values(scope).some(Boolean)} onClick={issue}>
        {t(discard ? "Discard proposal and replace external access token" : usable ? "Replace external access token" : "Create external access token")}
      </button>
      <button type="button" disabled={disabled || busy} onClick={refresh}>{t("Refresh external proposal")}</button>
      {grant?.active && !expired && <button type="button" disabled={disabled || busy} onClick={revoke}>{t("Revoke external access")}</button>}
    </div>
    {usable && grant && <p>{t("Access expires at {time}. Shared access includes {scope}.", {
      time: new Date(expiry).toLocaleTimeString(locale),
      scope: sharing.filter(([key]) => grant[key]).map(([, label]) => t(label).toLowerCase()).join(", "),
    })}</p>}
    {usable && token && <section aria-label={t("External access token")}>
      <p>{t("Copy this token into a private file for your client. The desk displays it once.")}</p>
      <p className="ps-ai-text"><code lang="en">{token}</code></p>
      <p className="ps-ai-text"><code lang="en">{`pressprout mcp --admin-origin ${window.location.origin} --token-file <path>`}</code></p>
      <button type="button" onClick={() => setToken("")}>{t("Hide external access token")}</button>
    </section>}
    {savedChanged && <p role="status">{t("Reload the article to review the current saved draft.")}</p>}
    {stale && !savedChanged && <p role="status">{t("This grant belongs to an earlier saved draft. Create a new token for the current draft.")}</p>}
    {grant && (!grant.active || expired) && <p role="status">{t("External access is no longer active.")}</p>}
    {usable && !proposal && !review?.cover_unavailable && <p role="status">{t("Waiting for an external proposal.")}</p>}
    {usable && review?.cover_unavailable && <p role="status">{t("The proposed cover is no longer available for review.")}</p>}
    {problem && <p role="alert">{isExternalEditorialMessage(problem) ? t(problem) : <span lang="en">{problem}</span>}</p>}
    {activity === "stage" && <p role="status">{t("Checking the selected proposal…")}</p>}
    {status && <p role="status">{t(status)}</p>}
    {proposal && usable && <section aria-label={t("Review external proposal")}>
      {reviewedParts.some(part => part !== "featured_image_version_id") && phraseReview.control}
      {reviewedParts.map(part => {
        const labels = proposals[part];
        const value = proposal[part];
        const reason = part !== "featured_image_version_id" && pendingBodySource ? "Fix the body HTML or revert your code changes before adding text to the body." :
          part === "paragraph" && paragraphStaged ? "This paragraph is already in the working draft." :
          part === "seo_description" && !can(session, "seo") ? "Only accounts with the SEO capability change these fields." :
          part === "seo_description" && seoChanged ? "The search description changed in your working draft." :
          part === "featured_image_version_id" ? coverChanged ? "The cover image changed in your working draft." :
            !cover ? "The proposed image is unavailable as a cover." : "" : "";
        return <section className="ps-block" key={part} aria-label={t(labels.region)}>
          <h3>{t(labels.heading)}</h3>
          {part === "paragraph" && <p>{t("Append this paragraph to the end of the working draft.")}</p>}
          {part === "seo_description" && <p>{t("Saved description:")} {savedSEO?.value ?
            <span lang={article.locale} dir="auto">{savedSEO.value}</span> : t("Empty")}</p>}
          {part === "featured_image_version_id" ? cover && <p className="ps-ai-text">{cover.name}</p> :
            <><p className="ps-ai-text">{value ? <span lang={article.locale} dir="auto">{value}</span> : t("Empty")}</p>
              {phraseReview.compare(value ?? "")}</>}
          {part === "featured_image_version_id" && cover && previewPath && <>
            <button type="button" disabled={disabled || activity === "review"} onClick={() => setPreview(preview === previewPath ? undefined : previewPath)}>
              {t(preview === previewPath ? "Hide cover preview" : "Preview proposed cover")}
            </button>
            {preview === previewPath && <MediaPreview key={previewPath} version={cover} path={previewPath}/>}
          </>}
          {reason && <p role="status">{t(reason)}</p>}
          <div className="ps-actions">
            <button type="button" disabled={disabled || busy || !!reason} onClick={() => stage(part)}>{t(labels.use)}</button>
            <button type="button" disabled={disabled || busy} onClick={() => grant && decide(grant.id, part)}>{t(labels.dismiss)}</button>
          </div>
        </section>;
      })}
      {artwork && <section className="ps-block" aria-label={t("Proposed artwork")}>
        <h3>{t("Artwork brief")}</h3>
        <p>{t(artwork.placement === "inline" ? "Proposed placement in the article body" : "Proposed placement as the featured image")}</p>
        <p className="ps-ai-text" lang={article.locale} dir="auto">{artwork.brief}</p>
        {review?.artwork_decision === "approved" ? <>
          <p role="status">{t("Artwork request approved.")}</p>
          {canGenerateArtwork(session) && <button type="button" disabled={disabled || busy} onClick={showArtwork}>{t("Open approved image request")}</button>}
        </> : review?.artwork_decision === "dismissed" ? <p role="status">{t("Artwork proposal dismissed.")}</p> : canReviewArtwork(session) && <>
          {canGenerateArtwork(session) && <p>{t("Approval sends this brief to the configured image provider and requests one private image. Review the result and its placement before saving the draft.")}</p>}
          {artworkNeedsRefresh && <p role="status">{t("Refresh the proposal to check the artwork decision.")}</p>}
          <div className="ps-actions">
            {canGenerateArtwork(session) && <button type="button" disabled={disabled || busy || artworkNeedsRefresh} onClick={() => decideArtwork("approve")}>{t("Approve and generate image")}</button>}
            <button type="button" disabled={disabled || busy || artworkNeedsRefresh} onClick={() => decideArtwork("dismiss")}>{t("Dismiss artwork proposal")}</button>
          </div>
        </>}
      </section>}
    </section>}
  </div>;
}
