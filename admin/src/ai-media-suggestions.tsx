import {useDeskLanguage, useMessages} from "./desk-language";
import {aiImageMessages, isAIImageMessage, type AIImageMessage} from "./ai-image-messages";
// Image suggestions require a separate review before local placement.
import {useEffect, useMemo, useRef, useState} from "react";
import {api, errorText, can} from "./api";
import type {Article, MediaVersion, Session} from "./api";
import {newID} from "./blocks";
import {recoveryAccount} from "./draft-recovery-store";
import {MediaPreview} from "./media-preview";
import {applyMediaProposal, inlineMediaProblem, inspectInlineBody, readMediaProposal} from "./ai-media-values";
import type {InlineDescription, MediaDraft, MediaPlacement, MediaProposal} from "./ai-media-values";

interface MediaSuggestionProps {article:Article; session:Session; draft:MediaDraft; disabled:boolean; apply:(draft:MediaDraft)=>void;}
export function AIMediaSuggestions(props:MediaSuggestionProps) {
  const t = useMessages(aiImageMessages);
  const {locale} = useDeskLanguage();
  const [opened,setOpened]=useState(false);
  return <details lang={locale} onToggle={event=>setOpened(event.currentTarget.open)}><summary>{t("Find an image with AI")}</summary>
    {opened && <MediaSuggestionReview {...props}/>}
  </details>;
}

function MediaSuggestionReview({article,session,draft,disabled,apply}:MediaSuggestionProps) {
  const t = useMessages(aiImageMessages);
  const [brief,setBrief]=useState("");
  const [prefix,setPrefix]=useState("");
  const [descriptionQuery,setDescriptionQuery]=useState("");
  const [placement,setPlacement]=useState<MediaPlacement | "">("");
  const [description,setDescription]=useState<InlineDescription>({alt:"",caption:"",decorative:false});
  const [review,setReview]=useState<{proposal:MediaProposal; cover:string}>();
  const [busy,setBusy]=useState(false);
  const [problem,setProblem]=useState("");
  const [message,setMessage]=useState<AIImageMessage | "">("");
  const [preview,setPreview]=useState(false);
  const pending=useRef(false);
  const request=useRef<AbortController | undefined>(undefined);
  const live=useRef({article,draft,disabled,apply,generation:0});
  live.current={article,draft,disabled,apply,generation:live.current.generation+(live.current.disabled !== disabled ? 1 : 0)};
  const reset=()=> {
    request.current?.abort();
    live.current.generation++;
    pending.current=false;
    setBusy(false);
    setReview(undefined);
    setPreview(false);
    setProblem("");
    setMessage("");
  };
  useEffect(()=>()=>request.current?.abort(),[]);
  useEffect(()=> {if (disabled) reset();},[disabled]);
  const begin=()=> {
    request.current?.abort();
    const controller=new AbortController();
    request.current=controller;
    pending.current=true;
    setBusy(true);
    setProblem("");
    setMessage("");
    return {controller,generation:live.current.generation,version:article.version};
  };
  const fresh=(operation:ReturnType<typeof begin>)=> !operation.controller.signal.aborted && !live.current.disabled &&
    operation.generation===live.current.generation && String(operation.version)===String(live.current.article.version);
  const limited=(operation:ReturnType<typeof begin>,milliseconds=10_000)=>AbortSignal.any([operation.controller.signal,AbortSignal.timeout(milliseconds)]);
  const query=descriptionQuery.trim();
  const byteProblem=new TextEncoder().encode(brief.trim()).length>4096 ? "Use at most 4096 UTF-8 bytes in the image-search brief." :
    new TextEncoder().encode(prefix).length>255 ? "Use at most 255 UTF-8 bytes in the literal filename prefix." :
    new TextEncoder().encode(query).length>256 ? "Use at most 256 UTF-8 bytes in the description search." : "";
  const coverConflict=review?.proposal.placement==="featured" && draft.featuredImage!==review.cover;
  const bodyBudget=useMemo(()=>review?.proposal.placement==="inline" ? inspectInlineBody(draft.body) : undefined,[draft.body,review]);
  const inlineProblem=review?.proposal.placement==="inline" && bodyBudget ? inlineMediaProblem(draft,review.proposal,description,bodyBudget) : "";
  const find=async()=> {
    if (disabled || pending.current || !brief.trim() || !placement || byteProblem) return;
    const operation=begin();
    const cover=live.current.draft.featuredImage;
    setReview(undefined);
    setPreview(false);
    try {
      const payload=await api<unknown>(`/content/${article.content_id}/ai-media-suggestions`,"POST",
        {brief:brief.trim(),prefix,placement,...(query ? {description_query:query} : {})},article.version,limited(operation,130_000));
      if (!fresh(operation)) throw new Error("The article or request changed. Request a new image suggestion.");
      const proposal=readMediaProposal(payload,article.draft_revision,placement,!!query);
      setReview({proposal,cover});
      setDescription({alt:"",caption:"",decorative:false});
      if (!proposal.image) setMessage(query
        ? "No matching available image was suggested. Try different description words or adjust the filename prefix."
        : "No matching available image was suggested. Try a different brief or literal filename prefix.");
    } catch (error) {if (!operation.controller.signal.aborted) setProblem(errorText(error));}
    finally {if (!operation.controller.signal.aborted) {pending.current=false;setBusy(false);}}
  };
  const accept=async()=> {
    if (!review?.proposal.image || disabled || pending.current || coverConflict || inlineProblem) return;
    const operation=begin();
    try {
      const current=await api<Session>("/session","GET",undefined,undefined,limited(operation));
      const account=recoveryAccount(session);
      if (!account || recoveryAccount(current)!==account || current.role!==session.role || !can(current, "content") || !current.ai_media_suggestions ||
        (current.locale && current.locale!==article.locale) ||
        (current.content_id && current.content_id!=="00000000-0000-0000-0000-000000000000" && current.content_id!==article.content_id)) {
        throw new Error("Your editing session changed. Sign in again and request a new image suggestion.");
      }
      const latest=await api<Article>(`/content/${article.content_id}`,"GET",undefined,undefined,limited(operation));
      if (!fresh(operation) || String(latest.version)!==String(article.version) || String(latest.draft_revision)!==String(article.draft_revision)) {
        setReview(undefined);
        throw new Error("The saved article changed. Reload it and request a new image suggestion.");
      }
      const image=review.proposal.image;
      const candidates=await api<{items:MediaVersion[]}>(`/media/selections/summaries?ids=${encodeURIComponent(image.version_id)}`,"GET",undefined,undefined,limited(operation));
      const available=candidates?.items?.find(item=>item.version_id===image.version_id);
      const prepared=review.proposal.placement==="featured" ? available?.featured_rendition : available?.inline_rendition;
      if (!fresh(operation) || !available || !prepared || (!can(current, "media") && !available.editorial) ||
        !["image/jpeg","image/png","image/gif","image/webp"].includes(available.detected_type)) {
        setReview(undefined);
        throw new Error("This image is no longer available for the selected placement. Request another suggestion.");
      }
      live.current.apply(applyMediaProposal(live.current.draft,review.proposal,review.cover,description,newID));
      setReview(undefined);
      setPreview(false);
      setMessage(review.proposal.placement==="featured" ? "Suggested featured image added to your working inputs. Use Save draft to keep it." :
        "Suggested inline image appended to your working body. Use Save draft to keep it.");
    } catch (error) {if (!operation.controller.signal.aborted) setProblem(errorText(error));}
    finally {if (!operation.controller.signal.aborted) {pending.current=false;setBusy(false);}}
  };
  return <div>
    <p>{t("The local text model receives your brief, the article language, the placement and up to 12 matching filenames. No pixels are shared. Operator searches can include prepared operator-only images.")}</p>
    <label>{t("Image-search brief")}<textarea aria-label={t("Image-search brief")} lang={article.locale} value={brief} maxLength={4096} disabled={disabled} onChange={event=>{reset();setBrief(event.target.value);}}/></label>
    <label>{t("Literal filename prefix (optional)")}<input value={prefix} maxLength={255} disabled={disabled} onChange={event=>{reset();setPrefix(event.target.value);}}/></label>
    <label>{t("Description search words (optional)")}<input value={descriptionQuery} maxLength={256} disabled={disabled}
      aria-describedby="ai-media-description-scope" onChange={event=>{reset();setDescriptionQuery(event.target.value);}}/></label>
    <p id="ai-media-description-scope">{t("Enter up to eight distinct words, such as reading room, to match operator-authored descriptions. In this mode the local model also receives the matching versions’ descriptions.")}</p>
    <label>{t("Suggested image placement")}<select aria-label={t("Suggested image placement")} value={placement} disabled={disabled} onChange={event=>{reset();setPlacement(event.target.value as MediaPlacement | "");}}>
      <option value="">{t("Choose placement")}</option><option value="featured">{t("Featured image")}</option><option value="inline">{t("Inline image")}</option>
    </select></label>
    {byteProblem && <p role="alert">{t(byteProblem)}</p>}
    <button type="button" disabled={disabled || busy || !brief.trim() || !placement || !!byteProblem} onClick={()=>void find()}>
      {t(query ? "Share brief, filenames and descriptions to find an image" : "Share brief and filenames to find an image")}</button>
    {problem && <p role="alert">{isAIImageMessage(problem) ? t(problem) : <span lang="en">{problem}</span>}</p>}
    {message && <p role="status">{t(message)}</p>}
    {review?.proposal.image && <section aria-label={t("Review suggested image")}>
      <h3>{review.proposal.image.name.trim() ? review.proposal.image.name : JSON.stringify(review.proposal.image.name)}</h3>
      <p>{t("Version")} <code>{review.proposal.image.version_id}</code> · {t(review.proposal.placement==="featured" ? "Featured image" : "Inline image")}</p>
      {review.proposal.image.description && <p>{t("Operator description:")} {review.proposal.image.description}</p>}
      {review.proposal.placement==="featured" && <p>{t("Your current featured image is {image}. Accepting this suggestion replaces it only if your selection has not changed since this request.", {image:draft.featuredImage || t("not selected")})}</p>}
      <button type="button" disabled={disabled || busy} aria-expanded={preview} onClick={()=>setPreview(value=>!value)}>{t(preview ? "Hide suggested image preview" : "Preview suggested image")}</button>
      {preview && <MediaPreview version={review.proposal.image} label="Approved image preview"
        path={`/content/${article.content_id}/ai-media-preview/${review.proposal.placement}/${review.proposal.image.version_id}?article_version=${article.version}`}/>}
      {review.proposal.placement==="inline" && <>
        <p>{t("Use details you have observed. The alt text and caption enter your working draft when you accept.")}</p>
        <label>{t("Suggested image alt text")}<input lang={article.locale} value={description.alt} disabled={disabled || busy || description.decorative}
          onChange={event=>setDescription(value=>({...value,alt:event.target.value}))}/></label>
        <label><input type="checkbox" checked={description.decorative} disabled={disabled || busy}
          onChange={event=>setDescription(value=>({...value,decorative:event.target.checked}))}/> {t("Suggested image is decorative")}</label>
        <label>{t("Suggested image caption (optional)")}<textarea aria-label={t("Suggested image caption (optional)")} lang={article.locale} value={description.caption} disabled={disabled || busy}
          onChange={event=>setDescription(value=>({...value,caption:event.target.value}))}/></label>
      </>}
      {coverConflict && <p role="status">{t("Your featured image changed. It will be kept. Request a new suggestion before replacing it.")}</p>}
      {inlineProblem && <p role="status">{isAIImageMessage(inlineProblem) ? t(inlineProblem) : <span lang="en">{inlineProblem}</span>}</p>}
      <div className="ps-actions"><button type="button" disabled={disabled || busy || !!coverConflict || !!inlineProblem} onClick={()=>void accept()}>
        {t(review.proposal.placement==="featured" ? "Use as featured image" : "Append suggested inline image")}</button>
        <button type="button" disabled={busy} onClick={()=>{setReview(undefined);setPreview(false);}}>{t("Dismiss suggested image")}</button></div>
    </section>}
  </div>;
}
