// Image, video and file fields pick a library version in the media picker, as the featured image does.
// The field stores only the version; alt text and captions come from the library when a theme
// renders it, so there is no per-placement text to copy here. A field is a compact tile: the
// thumbnail and name, a button to choose or replace, and × to remove an optional selection.
import {can} from "./api";
import {useRef, useState} from "react";
import type {ReactNode} from "react";
import {createPortal} from "react-dom";
import type {MediaVersion, Session} from "./api";
import {useDeskLanguage, useMessages} from "./desk-language";
import {fieldMessages} from "./custom-field-messages";
import {MediaPicker} from "./features/media";
import {MediaThumbnail} from "./features/media/media-thumbnail";
import {ClearButton, FieldHead} from "./features/editor/fields/field-parts";

export interface MediaFieldSummary {media?: MediaVersion; label: string}

/**
 * Fields sit inside the article's draft form, and a form inside a form breaks the picker's search:
 * render the picker in the body, and keep its submit from bubbling (through React) into the draft's
 * onSubmit, as the classic editor does for its own picker.
 */
function PickerHost({children}: {children: ReactNode}) {
  const {locale} = useDeskLanguage();
  return createPortal(<div className="ps-media-picker-host" lang={locale} onSubmit={event => event.stopPropagation()}>{children}</div>, document.body);
}

/** The chosen version's name and type, or what keeps it from showing. */
export function MediaSelection({id, summary, loading, failed, kind, session}: {
  id: string; summary?: MediaFieldSummary; loading: boolean; failed: boolean; kind: "image" | "file" | "video"; session: Session;
}) {
  const t = useMessages(fieldMessages);
  if (!id) return <span className="ps-muted">{t(kind === "video" ? "No video selected" : kind === "image" ? "No image selected" : "No file selected")}</span>;
  if (summary?.media) return <span className="ps-media-field-item">
    <span className="ps-media-field-thumb"><MediaThumbnail item={summary.media} withPreview={can(session, "media")}/></span>
    <span className="ps-media-field-name"><bdi>{summary.media.name}</bdi> <span className="ps-muted">· {summary.media.detected_type}</span></span>
  </span>;
  return <span className="ps-muted">{loading ? t("Loading details…") : failed ? t("Could not load the details.") : t("Unavailable version {id}", {id})}</span>;
}

const imagePath = "M4 5h16v14H4zM4 15l4-4 4 4 3-3 5 5M15 9.5a1.5 1.5 0 1 0 0-.01";
const filePath = "M7 3h7l5 5v13H7zM14 3v5h5";

/** One image, video or file field: the chosen version, and buttons that open the media picker. */
export function MediaField({label, kind, value, summary, required, removable, disabled, locale, session, loading, loadFailed, disabledIDs, compact, onChange}: {
  label: string; kind: "image" | "file" | "video"; value: string; summary?: MediaFieldSummary; required: boolean;
  /** True when clearing this required selection would also remove its enclosing optional group. */
  removable?: boolean;
  disabled: boolean;
  locale?: string; session: Session; loading: boolean; loadFailed: boolean;
  /** Versions the picker offers but cannot select, such as the other images of a gallery. */
  disabledIDs?: ReadonlySet<string>;
  /** An item of a gallery: no name line, and its own list tools instead of ×. */
  compact?: boolean;
  onChange: (id?: string) => void;
}) {
  const t = useMessages(fieldMessages);
  const [open, setOpen] = useState(false);
  const choose = useRef<HTMLButtonElement>(null);
  const image = kind === "image";
  const video = kind === "video";
  const clear = value && (!required || removable) && !disabled && !compact
    ? <ClearButton label={t(video ? "Remove video" : image ? "Remove image" : "Remove file")} onClick={() => onChange()}/> : undefined;
  return <div className={`ps-media-field${value ? " has-value" : ""}${compact ? " is-compact" : ""}`} role="group" aria-label={label}>
    {compact ? <span className="visually-hidden">{label}</span> : <FieldHead label={label} required={required} clear={clear}/>}
    <div className="ps-media-tile">
      {value ? <MediaSelection id={value} summary={summary} loading={loading} failed={loadFailed} kind={kind} session={session}/>
        : <><span className="ps-media-tile-empty" aria-hidden="true"><svg viewBox="0 0 24 24" width="22" height="22" fill="none" stroke="currentColor"
          strokeWidth="1.6" strokeLinecap="round" strokeLinejoin="round"><path d={image ? imagePath : filePath}/></svg></span>
          <span className="visually-hidden">{t(video ? "No video selected" : image ? "No image selected" : "No file selected")}</span></>}
      {!disabled && <button type="button" ref={choose} className="ps-media-choose" onClick={() => setOpen(true)}>
        {t(video ? (value ? "Replace video" : "Choose video") : value ? (image ? "Replace image" : "Replace file") : (image ? "Choose image" : "Choose file"))}</button>}
    </div>
    {/* Keeps a required, empty field from saving; the picker button takes the focus. */}
    <input className="visually-hidden" tabIndex={-1} aria-hidden="true" value={value} required={required} onChange={() => undefined}
      onInvalid={event => { event.preventDefault(); choose.current?.focus(); }}/>
    {open && <PickerHost><MediaPicker session={session} title={label} kind={kind} locale={locale} initialSelection={value ? [value] : []} disabledIDs={disabledIDs}
      confirmLabel={t(video ? "Use this video" : image ? "Use this image" : "Use this file")}
      onSelect={picks => { setOpen(false); if (picks[0]) onChange(picks[0].version.version_id); }}
      onClose={() => { setOpen(false); requestAnimationFrame(() => choose.current?.focus()); }}/></PickerHost>}
  </div>;
}

/** Adds versions to a gallery field: several at once, skipping images already in it. */
export function GalleryAdd({label, selected, room, locale, session, onAdd}: {
  label: string; selected: ReadonlySet<string>; room: number; locale?: string; session: Session; onAdd: (ids: string[]) => void;
}) {
  const t = useMessages(fieldMessages);
  const [open, setOpen] = useState(false);
  const button = useRef<HTMLButtonElement>(null);
  return <>
    <button type="button" ref={button} className="ps-gallery-add" disabled={room <= 0} onClick={() => setOpen(true)}>{t("Add image to {label}", {label})}</button>
    {open && <PickerHost><MediaPicker session={session} title={t("Add image to {label}", {label})} kind="image" multiple limit={room} locale={locale} disabledIDs={selected}
      confirmLabel={t("Add to gallery")}
      onSelect={picks => { setOpen(false); onAdd(picks.map(pick => pick.version.version_id).filter(id => !selected.has(id))); }}
      onClose={() => { setOpen(false); requestAnimationFrame(() => button.current?.focus()); }}/></PickerHost>}
  </>;
}
