import {useDeskLanguage, useMessages} from "./desk-language";
import {aiImageMessages, isAIImageMessage, type AIImageMessage} from "./ai-image-messages";
import {useEffect, useMemo, useRef, useState} from "react";
import {api, errorText, can} from "./api";
import type {Article, MediaVersion, Session} from "./api";
import {applyMediaProposal, imagePlacementOptions, imagePlacementWitness, inlineMediaProblem} from "./ai-media-values";
import type {InlineDescription, MediaDraft, MediaProposal} from "./ai-media-values";
import {newID} from "./blocks";
import {recoveryAccount} from "./draft-recovery-store";
import {ImageGenerations} from "./image-generations";
import type {ApprovedArtwork} from "./external-editorial";

interface EditorProps {
  article: Article;
  session: Session;
  draft: MediaDraft;
  disabled: boolean;
  apply: (draft: MediaDraft) => void;
  approvedArtwork?: ApprovedArtwork;
  closeArtwork?: () => void;
}
interface Target {
  requestID: string;
  version: string;
  revision: string;
  position: string;
  witness: string;
}
type Choices = ReturnType<typeof imagePlacementOptions>;
const emptyDescription: InlineDescription = {alt:"", caption:"", decorative:false};
const imageTypes = new Set(["image/jpeg", "image/png", "image/gif", "image/webp"]);

function PlacementPicker({position, choose, getChoices, disabled, approvedPlacement}: {
  position: string; choose: (position:string) => void; getChoices:()=>Choices; disabled:boolean; approvedPlacement?: ApprovedArtwork["placement"];
}) {
  const t = useMessages(aiImageMessages);
  const options: Pick<Choices, "ids" | "problem"> = approvedPlacement === "featured" ? {ids:[], problem:""} : getChoices();
  const missing = position.startsWith("after:") && !options.ids.includes(position.slice(6));
  return <label>{t("Illustration placement")}<select aria-label={t("Illustration placement")} value={position} disabled={disabled} onChange={event => choose(event.target.value)}>
    {approvedPlacement !== "inline" && <option value="featured">{t("Featured image")}</option>}
    {approvedPlacement !== "featured" && <>
      {approvedPlacement === "inline" && <option value="" disabled>{t("Choose an insertion point")}</option>}
      <option value="beginning" disabled={!!options.problem}>{t("Beginning of article body")}</option>
      {options.ids.map((id, index) => <option value={"after:" + id} key={id}>{t("After block {number}", {number:index + 1})}</option>)}
      {missing && <option value={position} disabled>{t("Previous block unavailable")}</option>}
      <option value="end" disabled={!!options.problem}>{t("End of article body")}</option>
    </>}
  </select></label>;
}

export function ArticleImageGeneration(props: EditorProps) {
  const {session, article} = props;
  if (!can(session, "content") || !can(session, "media") || !session.ai_image_generation || !recoveryAccount(session)) return null;
  return <ArticleIllustration key={JSON.stringify([article.content_id, recoveryAccount(session), session.role, session.locale, session.content_id])} {...props}/>;
}

function ArticleIllustration(props: EditorProps) {
  const t = useMessages(aiImageMessages);
  const {article, session, draft, disabled, approvedArtwork, closeArtwork} = props;
  const [position, choose] = useState(approvedArtwork?.placement === "inline" ? "" : "featured");
  const [target, setTarget] = useState<Target>();
  // The job can take minutes. Parse a potentially large working document only
  // when a placement control needs it, and share the result across controls.
  const getChoices = useMemo(() => {
    let choices:Choices | undefined;
    return () => choices ??= imagePlacementOptions(draft.body);
  }, [draft.body]);
  const selection = () => {
    if (position === "featured") return {witness:draft.featuredImage, problem:""};
    if (!position) return {witness:"", problem:"Choose where to insert the illustration in the article body."};
    const choices = getChoices();
    if (choices.problem) return {witness:"", problem:choices.problem};
    try {return {witness:imagePlacementWitness(choices.ids, position), problem:""};}
    catch {return {witness:"", problem:"The selected block is unavailable. Choose a new position."};}
  };
  // Bind to the editor's choice before the worker starts. Text, captions and
  // private briefs never enter the tab's request-ID recovery record.
  const bind = (requestID:string) => {
    const selected = selection();
    if (disabled || selected.problem) return;
    setTarget({requestID, version:String(article.version), revision:String(article.draft_revision), position, witness:selected.witness});
  };
  const picker = <PlacementPicker position={position} choose={choose} getChoices={getChoices} disabled={disabled}/>;
  return <>{approvedArtwork && <button type="button" disabled={disabled} onClick={closeArtwork}>{t("Back to image requests")}</button>}
    <ImageGenerations session={session} articleWorkflow={{
    articleID:article.content_id, locale:article.locale, approvedRequestID:approvedArtwork?.id, onRequest:bind, canRequest:() => !disabled && !selection().problem,
    requestOptions:picker,
    renderCompleted:(requestID, versionID, refreshing) => {
      const selected = selection();
      // A recovered job or a recent library job has no trusted local target.
      // Reusing its finished image requires a fresh choice, never another job.
      const bindingNotice = () => {
        if (target?.requestID !== requestID) return "Choose where this completed image belongs in the current draft.";
        if (target.version !== String(article.version) || target.revision !== String(article.draft_revision)) return "The saved article changed. Review the placement for this revision.";
        if (target.position !== position) return "Confirm the new placement for this image.";
        if (target.witness !== selected.witness) return position === "featured" ?
          "Your featured image changed. Confirm the current selection before replacing it." :
          "The surrounding blocks changed. Choose the insertion point again.";
        return "";
      };
      const notice = selected.problem || bindingNotice();
      return <PlacementReview key={JSON.stringify([requestID, versionID, String(article.version)])} {...props} disabled={disabled || refreshing}
        versionID={versionID} position={position} choose={choose} getChoices={getChoices} target={notice ? undefined : target}
        bind={() => bind(requestID)} selectionProblem={selected.problem} notice={notice}/>;
    },
  }}/></>;
}

async function readImage(versionID:string, signal:AbortSignal) {
  const page = await api<{items:MediaVersion[]}>("/media/selections/summaries?ids=" + encodeURIComponent(versionID), "GET", undefined, undefined, signal);
  const image = page.items.find(item => item.version_id === versionID && imageTypes.has(item.detected_type));
  if (!image) throw new Error("The generated version is unavailable in this site's image library.");
  return image;
}

interface ReviewProps extends EditorProps {
  versionID:string; position:string; choose:(position:string)=>void; getChoices:()=>Choices;
  target?:Target; bind:()=>void; selectionProblem:string; notice:string;
}

function PlacementReview(props: ReviewProps) {
  const t = useMessages(aiImageMessages);
  const {locale} = useDeskLanguage();
  const {article, session, draft, disabled, versionID, position, choose, getChoices, target, bind, selectionProblem, notice} = props;
  const [description, setDescription] = useState(emptyDescription);
  const [image, setImage] = useState<MediaVersion>();
  const [attempt, setAttempt] = useState(0);
  const [busy, setBusy] = useState(false);
  const [placed, setPlaced] = useState(false);
  const [problem, setProblem] = useState("");
  const [message, setMessage] = useState<AIImageMessage | "">("");
  const request = useRef<AbortController | undefined>(undefined);
  const live = useRef(props);
  live.current = props;
  const kind = position === "featured" ? "featured" : "inline";
  const ready = image?.[kind === "featured" ? "featured_rendition" : "inline_rendition"] === true;
  const proposal:MediaProposal = {revision:article.draft_revision, placement:kind, image:{version_id:versionID, name:image?.name ?? ""}};
  const descriptionProblem = kind === "inline" ? inlineMediaProblem(draft, proposal, description, getChoices()) : "";

  useEffect(() => {
    const controller = new AbortController();
    const signal = AbortSignal.any([controller.signal, AbortSignal.timeout(10_000)]);
    setProblem("");
    void readImage(versionID, signal).then(result => {
      if (!controller.signal.aborted) setImage(result);
    }).catch(error => {if (!controller.signal.aborted) setProblem(errorText(error));});
    return () => controller.abort();
  }, [versionID, attempt]);

  useEffect(() => {
    // A lock, rebind or change of placement invalidates a pending operation.
    // Cleanup deliberately leaves an already prepared derivative in the library.
    setBusy(false);
    return () => {request.current?.abort(); request.current = undefined;};
  }, [disabled, target, position]);

  async function act(action:"prepare" | "stage") {
    if (!target || disabled || request.current || !image || (action === "stage" && (!ready || descriptionProblem))) return;
    const controller = new AbortController();
    request.current = controller;
    setBusy(true);
    setMessage("");
    setProblem("");
    const signal = AbortSignal.any([controller.signal, AbortSignal.timeout(15_000)]);
    const currentTarget = () => !controller.signal.aborted && live.current.target === target && !live.current.disabled;
    try {
      // The job may outlive a login, grant or revision. Check the live access and
      // immutable media version for both approval and staging. Save stays separate.
      const [account, saved, available] = await Promise.all([
        api<Session>("/session", "GET", undefined, undefined, signal),
        api<Article>("/content/" + article.content_id, "GET", undefined, undefined, signal),
        readImage(versionID, signal),
      ]);
      if (!currentTarget()) return;
      if (recoveryAccount(account) !== recoveryAccount(session) || account.role !== session.role ||
          !can(account, "media") || !can(account, "content") || !account.ai_image_generation ||
          (account.locale && account.locale !== article.locale) ||
          (account.content_id && account.content_id !== "00000000-0000-0000-0000-000000000000" && account.content_id !== article.content_id)) {
        throw new Error("Your editing session changed. Reopen the article with operator access.");
      }
      if (saved.content_id !== article.content_id || saved.trashed || saved.locale !== article.locale ||
          String(saved.version) !== target.version || String(saved.draft_revision) !== target.revision) {
        throw new Error("The saved article changed. Load its current version and choose a placement again.");
      }
      const flag = kind === "featured" ? "featured_rendition" : "inline_rendition";
      setImage(available);
      if (action === "prepare") {
        if (!available[flag]) {
          const receipt = await api<Pick<MediaVersion, typeof flag>>("/media/versions/" + versionID + "/" + kind + "-rendition",
            "PUT", {enabled:true}, undefined, signal);
          if (!currentTarget()) return;
          if (receipt[flag] !== true) throw new Error("The media library could not confirm rendition preparation. Check availability again.");
          setImage({...available, [flag]:true});
        }
        setMessage(kind === "featured" ? "Public featured rendition prepared. Review the placement before adding it to the draft." :
          "Public inline rendition prepared. Review the placement before adding it to the draft.");
        return;
      }
      if (!available[flag]) throw new Error("The rendition approval changed. Prepare it again before adding the image.");
      const latest = live.current;
      latest.apply(applyMediaProposal(latest.draft, proposal, target.witness, description, newID, position));
      setPlaced(true);
      setMessage(kind === "featured" ? "Featured image set in the working draft. Use Save draft to keep it." :
        "Image inserted in the working draft. Use Save draft to keep it.");
    } catch (error) {
      if (!controller.signal.aborted) setProblem(errorText(error));
    } finally {
      if (request.current === controller) {request.current = undefined; setBusy(false);}
    }
  }

  if (placed) return <section lang={locale} aria-label={t("Place generated image")}><h3>{t("Place generated image")}</h3>
    <p role="status">{message && t(message)}</p>
    <button type="button" disabled={disabled} onClick={() => {setPlaced(false); setMessage(""); setDescription(emptyDescription);}}>{t("Choose another placement")}</button>
  </section>;
  return <section lang={locale} aria-label={t("Place generated image")}>
    <h3>{t("Place generated image")}</h3>
    <PlacementPicker getChoices={getChoices} position={position} choose={choose} disabled={disabled || busy}
      approvedPlacement={props.approvedArtwork?.placement}/>
    {!target && <><p role="status">{isAIImageMessage(notice) ? t(notice) : <span lang="en">{notice}</span>}</p>
      <button type="button" disabled={disabled || busy || !!selectionProblem} onClick={() => {setMessage(""); setProblem(""); bind();}}>{t("Use this placement")}</button></>}
    {problem && <p role="alert">{isAIImageMessage(problem) ? t(problem) : <span lang="en">{problem}</span>}</p>}
    {message && <p role="status">{t(message)}</p>}
    {!image && problem && <button type="button" onClick={() => setAttempt(value => value + 1)}>{t("Check image availability")}</button>}
    {image && !ready && <><p>{t("Preparing this rendition approves its public delivery on articles that publish the image in this placement.")}</p>
      <button type="button" disabled={disabled || busy || !target} onClick={() => void act("prepare")}>{t(kind === "featured" ? "Prepare featured rendition" : "Prepare inline rendition")}</button></>}
    {kind === "inline" && <>
      <label>{t("Generated image alt text")}<input lang={article.locale} value={description.alt} disabled={disabled || busy || description.decorative}
        onChange={event => setDescription({...description, alt:event.target.value})}/></label>
      <label><input type="checkbox" checked={description.decorative} disabled={disabled || busy}
        onChange={event => setDescription({...description, decorative:event.target.checked})}/>{t("Generated image is decorative")}</label>
      <label>{t("Generated image caption")}<textarea aria-label={t("Generated image caption")} lang={article.locale} value={description.caption} disabled={disabled || busy}
        onChange={event => setDescription({...description, caption:event.target.value})}/></label>
      {descriptionProblem && <p role="status">{isAIImageMessage(descriptionProblem) ? t(descriptionProblem) : <span lang="en">{descriptionProblem}</span>}</p>}
    </>}
    <button type="button" disabled={disabled || busy || !target || !ready || !!descriptionProblem}
      onClick={() => void act("stage")}>{t(kind === "featured" ? "Set generated cover" : "Insert generated image")}</button>
  </section>;
}
