import {useLayoutEffect, useRef, useState} from "react";
import {api, errorText, writeJSON} from "./api";
import {BlocksEditor} from "./blocks";
import {referenceID, useReferenceSummaries} from "./reference-picker";
import type {Article, Session} from "./api";
import {MediaField} from "./media-field";
import {useDeskLanguage, useMessages} from "./desk-language";
import {classicReviewMessages, editableBlockCount} from "./classic-review-messages";
import {WordPressSource} from "./wordpress-source";

interface ClassicImage {id: string; filename: string; alt: string; alt_missing?: boolean; caption?: string;}
interface ImageMapping {id: string; version_id: string;}
interface Review {
  body?: unknown;
  blocks?: number;
  held?: string;
  images?: ClassicImage[];
  issue?: {line: number; tag?: string; attribute?: string;};
}

const heldReasons: Record<string, keyof typeof classicReviewMessages> = {
  source_only_required: "This draft already has native blocks or lacks retained WordPress source.",
  empty_source: "The retained source has no prose to convert.",
  block_editor_source: "This source uses WordPress block editor markup.",
  shortcodes: "This source includes WordPress shortcodes.",
  unsupported_inline_markup: "Some inline formatting or headings have no equivalent native block.",
  unsupported_image_markup: "An image has a link, surrounding markup or attributes the native image block cannot preserve.",
  unsupported_list: "A list uses a structure or formatting the native list editor cannot preserve.",
  unsupported_structure: "The source has unbalanced tags or nested markup the editor cannot preserve.",
  unsupported_elements: "The source has elements outside the supported Classic text, list and image vocabulary.",
  unsupported_attributes: "The source uses formatting, link options or attributes the editor cannot preserve.",
  native_limits: "The conversion exceeds native document limits.",
  invalid_image_mapping: "One or more image selections are unavailable. Choose an eligible media version for each image.",
};
const noOpaqueBlocks = new Set<string>();

function onlyWordPressSource(body: unknown) {
  const doc = body as {format?: string; version?: number; blocks?: {type?: string; attrs?: {source_html?: unknown}}[]} | null;
  if (doc?.format === "pressprout.blocks" && doc.version === 1 && Array.isArray(doc.blocks) &&
    doc.blocks.length === 1 && doc.blocks[0]?.type === "wordpress.source") return doc.blocks[0];
}

export function ClassicReviewPanel({article, body, disabled, apply, session}: {
  article: Article; body: string; disabled: boolean; apply: (next: string) => void;
  /** Image versions for the source's images come from the media picker. */
  session: Session;
}) {
  const {locale} = useDeskLanguage();
  const t = useMessages(classicReviewMessages);
  const [review, setReview] = useState<Review>();
  const [images, setImages] = useState<ClassicImage[]>([]);
  const [selections, setSelections] = useState<ReadonlyMap<string, string>>(() => new Map());
  const [problem, setProblem] = useState("");
  const [busy, setBusy] = useState(false);
  const [applied, setApplied] = useState(false);
  const active = useRef<AbortController | undefined>(undefined);
  const retained = onlyWordPressSource(article.body);
  const current = !!retained && writeJSON(article.body, true) === body;
  const summaries = useReferenceSummaries("media", article.content_id, [...selections.values()]);

  useLayoutEffect(() => {
    if (!current) setBusy(false);
    return () => active.current?.abort();
  }, [current]);

  if (!retained) return null;

  const preview = async (mappings?: ImageMapping[]) => {
    if (disabled || busy || !current) return;
    active.current?.abort();
    const request = new AbortController();
    active.current = request;
    setBusy(true);
    setReview(undefined);
    setProblem("");
    setApplied(false);
    if (!mappings) {
      setImages([]);
      setSelections(new Map());
    }
    try {
      const result = await api<Review>(`/content/${article.content_id}/wordpress-classic-preview`, "POST",
        mappings ? {images: mappings} : undefined, article.version, request.signal);
      if (request.signal.aborted) return;
      setReview(result);
      if (result.held === "image_mapping_required" && result.images) setImages(result.images);
    } catch (error) {
      if (!request.signal.aborted) setProblem(errorText(error));
    } finally {
      if (!request.signal.aborted) setBusy(false);
    }
  };
  const mappings = images.flatMap(image => {
    const version = selections.get(image.id);
    return version ? [{id: image.id, version_id: version}] : [];
  });
  const proposed = review?.body ? writeJSON(review.body, true) : "";
  const issue = review?.issue;
  return <details lang={locale}>
    <summary>{t("Convert WordPress Classic text")}</summary>
    {applied && !current && <p role="status">{t("Native blocks added to the working draft. Use Save draft to keep them.")}</p>}
    {!current && !applied && <p>{t("Save or undo changes to the body before previewing conversion.")}</p>}
    <button type="button" disabled={disabled || busy || !current} onClick={() => void preview()}>{t("Preview Classic conversion")}</button>
    {busy && <p role="status">{t("Preparing Classic conversion preview…")}</p>}
    {current && problem && <p role="alert">{t("Could not preview Classic conversion.")} <span lang="en">{problem}</span></p>}
    {current && review?.held && review.held !== "image_mapping_required" && <p role="status">
      {t("Source held. {reason}", {reason:t(Object.hasOwn(heldReasons, review.held)
        ? heldReasons[review.held] : "The draft requires manual review.")})}
    </p>}
    {current && review?.held && issue && Number.isSafeInteger(issue.line) && issue.line > 0 && <>
      <p>{t("Source line {line}", {line:issue.line})}
        {issue.tag && <> · {t("Tag")} <code>{issue.tag}</code></>}
        {issue.attribute && <> · {t("Attribute")} <code>{issue.attribute}</code></>}
      </p>
      {typeof retained.attrs?.source_html === "string" &&
        <WordPressSource source={retained.attrs.source_html} locale={article.locale} line={issue.line}/>}
    </>}
    {current && images.length > 0 && <section aria-label={t("Map Classic images")}>
      <p>{t("Choose a media version for each image in source order. Each becomes a separate image block. Review the surrounding paragraphs before applying the conversion.")}</p>
      <ol>
        {images.map((image, index) => {
          const value = selections.get(image.id) ?? "";
          const summary = summaries.lookup(value);
          return <li key={image.id}>
            <p><bdi>{image.filename}</bdi></p>
            <p>{image.alt_missing ? t("No alt text in source") : image.alt === "" ? t("Empty alt text (decorative)") :
              <>{t("Alt text")} · <span lang={article.locale}>{image.alt}</span></>}</p>
            {image.caption && <p>{t("Caption")} · <span lang={article.locale}>{image.caption}</span></p>}
            <MediaField kind="image" label={t("Image {index}: {filename}", {index:index + 1, filename:image.filename})} value={value} required={false}
              session={session} summary={typeof summary === "object" ? summary : undefined} disabled={disabled}
              loading={!!value && !summary} loadFailed={summary === "failed"} onChange={id => {
                const next = referenceID(id ?? "");
                if (next === value) return;
                active.current?.abort();
                setBusy(false);
                setReview(undefined);
                setProblem("");
                setSelections(previous => {
                  const updated = new Map(previous);
                  if (next) updated.set(image.id, next);
                  else updated.delete(image.id);
                  return updated;
                });
              }}/>
            {typeof summary === "object" && summary.inlinePrepared === false &&
              <p className="ps-muted">{t("An administrator can prepare this version in Media for public use.")}</p>}
          </li>;
        })}
      </ol>
      {summaries.failed && <button type="button" onClick={summaries.retry}>{t("Retry image details")}</button>}
      <button type="button" disabled={disabled || busy || mappings.length !== images.length}
        onClick={() => void preview(mappings)}>{t("Preview mapped conversion")}</button>
    </section>}
    {proposed && current && !applied && <section aria-label={t("Proposed native blocks")}>
      <p>{typeof review?.blocks === "number" && <>{editableBlockCount(locale, review.blocks)} </>}
        {t("The original WordPress source stays in the draft.")}</p>
      <BlocksEditor preferStructured value={proposed} change={() => {}} disabled={true} referenceScope={article.content_id}
        locale={article.locale} savedOpaque={noOpaqueBlocks}/>
      <button type="button" disabled={disabled || busy || !current} onClick={() => {
        apply(proposed);
        setReview(undefined);
        setImages([]);
        setSelections(new Map());
        setApplied(true);
      }}>{t("Use converted blocks")}</button>
    </section>}
  </details>;
}
