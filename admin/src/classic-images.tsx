import {can} from "./api";
import {useEffect, useId, useState, useSyncExternalStore} from "react";
import {createPortal} from "react-dom";
import type {MediaVersion, Session} from "./api";
import {useDeskLanguage, useMessages} from "./desk-language";
import {defineMessages} from "./desk-language-packs";
import {MediaThumbnail} from "./features/media/media-thumbnail";
import {Modal} from "./features/media/ui/modal";
import {richHTMLImageLimits} from "./rich-html";
import type {ClassicImageViews, ImageAttrs, ImageView} from "./classic-image-views";

// The classic editor's inline images as the author sees them: the library preview (operators) or
// the file's name and type (editors), the caption, and tools to replace the image, edit its alt
// text and caption, or remove it. Enter on a selected image opens its details too.

export const classicImageMessages = defineMessages("classic-images", [
  "Image: {name}",
  "Image",
  "Replace image",
  "Edit image details",
  "Remove image",
  "Image details",
  "Close",
  "Alt text",
  "Describe the image for readers who cannot see it.",
  "Decorative image",
  "Caption",
  "Update",
  "Cancel",
  "Loading image details…",
  "Image unavailable",
  "Could not load image details",
  "No alt text",
  "Use at most {limit} UTF-8 bytes.",
]);

/** What the editor knows about a library version: its details, or why it has none. */
export type ImageSummary = {media?: MediaVersion; label: string} | "unavailable" | "failed" | undefined;

const encoder = new TextEncoder();

export function ClassicImages({views, session, locale, disabled, summary, onReplace}: {
  views: ClassicImageViews;
  session?: Session;
  /** The article's content language, for the alt text and caption fields. */
  locale: string;
  disabled: boolean;
  summary: (versionID: string) => ImageSummary;
  /** Opens the media picker to replace the image; undefined without a session. */
  onReplace?: (key: number) => void;
}) {
  const list = useSyncExternalStore(views.subscribe, views.getSnapshot);
  const [details, setDetails] = useState<number>();
  useEffect(() => {
    views.openDetails = disabled ? undefined : key => setDetails(key);
    return () => { views.openDetails = undefined; };
  }, [views, disabled]);
  const open = details === undefined ? undefined : views.view(details);
  return <>
    {list.map(view => createPortal(<ClassicImage view={view} session={session} disabled={disabled} summary={summary(view.attrs.versionID)}
      onReplace={onReplace} onDetails={() => setDetails(view.key)} onRemove={() => views.commands?.remove(view.key)}/>, view.element, String(view.key)))}
    {open && <ImageDetails attrs={open.attrs} locale={locale} onClose={() => setDetails(undefined)}
      onSave={attrs => { views.commands?.update(open.key, attrs); setDetails(undefined); }}/>}
  </>;
}

function ClassicImage({view, session, disabled, summary, onReplace, onDetails, onRemove}: {
  view: ImageView; session?: Session; disabled: boolean; summary: ImageSummary;
  onReplace?: (key: number) => void; onDetails: () => void; onRemove: () => void;
}) {
  const t = useMessages(classicImageMessages);
  const {locale: deskLocale} = useDeskLanguage();
  const media = typeof summary === "object" ? summary.media : undefined;
  const name = media?.name ?? view.attrs.versionID;
  const {alt, caption, decorative} = view.attrs;
  return <figure className="ps-classic-image-frame" lang={deskLocale} role="group" aria-label={t("Image: {name}", {name})}>
    <div className="ps-classic-image-media">
      {media ? <MediaThumbnail item={media} withPreview={can(session, "media")}/>
        : <span className="ps-image-placeholder">{summary === "failed" ? t("Could not load image details")
          : summary === "unavailable" ? t("Image unavailable") : t("Loading image details…")}</span>}
    </div>
    {caption && <figcaption>{caption}</figcaption>}
    {!decorative && !alt && <p className="ps-classic-image-note">{t("No alt text")}</p>}
    {!disabled && <div className="ps-classic-image-tools">
      {onReplace && <button type="button" className="btn btn-sm" onClick={() => onReplace(view.key)}>{t("Replace image")}</button>}
      <button type="button" className="btn btn-sm" onClick={onDetails}>{t("Edit image details")}</button>
      <button type="button" className="btn btn-sm ps-danger-text" onClick={onRemove}>{t("Remove image")}</button>
    </div>}
  </figure>;
}

function ImageDetails({attrs, locale, onClose, onSave}: {
  attrs: ImageAttrs; locale: string; onClose: () => void; onSave: (attrs: Partial<ImageAttrs>) => void;
}) {
  const t = useMessages(classicImageMessages);
  const {locale: deskLocale} = useDeskLanguage();
  const id = useId();
  const [alt, setAlt] = useState(attrs.alt);
  const [caption, setCaption] = useState(attrs.caption);
  const [decorative, setDecorative] = useState(attrs.decorative);
  const altTooLong = encoder.encode(alt).length > richHTMLImageLimits.alt;
  const captionTooLong = encoder.encode(caption).length > richHTMLImageLimits.caption;
  // The dialog lives in the page body, outside the draft form and the editable text.
  return createPortal(<div lang={deskLocale}><Modal title={t("Image details")} closeLabel={t("Close")} onClose={onClose} className="ps-image-details"
    footer={<>
      <button type="button" className="rc-button" onClick={onClose}>{t("Cancel")}</button>
      <button type="button" className="rc-button rc-button-primary" disabled={altTooLong || captionTooLong}
        onClick={() => onSave({alt: decorative ? "" : alt, caption, decorative})}>{t("Update")}</button>
    </>}>
    <div className="ps-image-details-fields">
      <label htmlFor={`${id}-alt`}>{t("Alt text")}</label>
      <input id={`${id}-alt`} lang={locale || undefined} value={decorative ? "" : alt} disabled={decorative} aria-describedby={`${id}-alt-help`}
        aria-invalid={altTooLong || undefined} onChange={event => setAlt(event.target.value)}/>
      <p id={`${id}-alt-help`} className="ps-muted">{altTooLong ? t("Use at most {limit} UTF-8 bytes.", {limit: richHTMLImageLimits.alt})
        : t("Describe the image for readers who cannot see it.")}</p>
      <label className="ps-checkbox"><input type="checkbox" checked={decorative} onChange={event => setDecorative(event.target.checked)}/> {t("Decorative image")}</label>
      <label htmlFor={`${id}-caption`}>{t("Caption")}</label>
      <textarea id={`${id}-caption`} rows={3} lang={locale || undefined} value={caption} aria-invalid={captionTooLong || undefined}
        aria-describedby={captionTooLong ? `${id}-caption-help` : undefined} onChange={event => setCaption(event.target.value)}/>
      {captionTooLong && <p id={`${id}-caption-help`} className="ps-muted">{t("Use at most {limit} UTF-8 bytes.", {limit: richHTMLImageLimits.caption})}</p>}
    </div>
  </Modal></div>, document.body);
}
