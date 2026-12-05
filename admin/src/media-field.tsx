// Image and file fields pick a library version in the media picker, as the featured image does.
// The field stores only the version; alt text and captions come from the library when a theme
// renders it, so there is no per-placement text to copy here.
import {can} from "./api";
import {useRef, useState} from "react";
import type {ReactNode} from "react";
import {createPortal} from "react-dom";
import type {MediaVersion, Session} from "./api";
import {useDeskLanguage, useMessages} from "./desk-language";
import {fieldMessages} from "./custom-field-messages";
import {MediaPicker} from "./features/media";
import {MediaThumbnail} from "./features/media/media-thumbnail";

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
  id: string; summary?: MediaFieldSummary; loading: boolean; failed: boolean; kind: "image" | "file"; session: Session;
}) {
  const t = useMessages(fieldMessages);
  if (!id) return <span className="ps-muted">{t(kind === "image" ? "No image selected" : "No file selected")}</span>;
  if (summary?.media) return <span className="ps-media-field-item">
    <span className="ps-media-field-thumb"><MediaThumbnail item={summary.media} withPreview={can(session, "media")}/></span>
    <span><bdi>{summary.media.name}</bdi> <span className="ps-muted">· {summary.media.detected_type}</span></span>
  </span>;
  return <span className="ps-muted">{loading ? t("Loading details…") : failed ? t("Could not load the details.") : t("Unavailable version {id}", {id})}</span>;
}

/** One image or file field: the chosen version, and buttons that open the media picker. */
export function MediaField({label, kind, value, summary, required, disabled, locale, session, loading, loadFailed, disabledIDs, onChange}: {
  label: string; kind: "image" | "file"; value: string; summary?: MediaFieldSummary; required: boolean; disabled: boolean;
  locale?: string; session: Session; loading: boolean; loadFailed: boolean;
  /** Versions the picker offers but cannot select, such as the other images of a gallery. */
  disabledIDs?: ReadonlySet<string>;
  onChange: (id?: string) => void;
}) {
  const t = useMessages(fieldMessages);
  const [open, setOpen] = useState(false);
  const choose = useRef<HTMLButtonElement>(null);
  const image = kind === "image";
  return <div className="ps-media-field" role="group" aria-label={label}>
    <span className="ps-media-field-label">{label}</span>
    <MediaSelection id={value} summary={summary} loading={loading} failed={loadFailed} kind={kind} session={session}/>
    {/* Keeps a required, empty field from saving; the picker button takes the focus. */}
    <input className="visually-hidden" tabIndex={-1} aria-hidden="true" value={value} required={required} onChange={() => undefined}
      onInvalid={event => { event.preventDefault(); choose.current?.focus(); }}/>
    {!disabled && <div className="ps-actions">
      <button type="button" ref={choose} onClick={() => setOpen(true)}>
        {t(value ? (image ? "Replace image" : "Replace file") : (image ? "Choose image" : "Choose file"))}</button>
      {value && !required && <button type="button" onClick={() => onChange()}>{t(image ? "Remove image" : "Remove file")}</button>}
    </div>}
    {open && <PickerHost><MediaPicker session={session} title={label} kind={kind} locale={locale} initialSelection={value ? [value] : []} disabledIDs={disabledIDs}
      confirmLabel={t(image ? "Use this image" : "Use this file")}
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
    <button type="button" ref={button} disabled={room <= 0} onClick={() => setOpen(true)}>{t("Add image to {label}", {label})}</button>
    {open && <PickerHost><MediaPicker session={session} title={t("Add image to {label}", {label})} kind="image" multiple locale={locale} disabledIDs={selected}
      confirmLabel={t("Add to gallery")}
      onSelect={picks => { setOpen(false); onAdd(picks.map(pick => pick.version.version_id).filter(id => !selected.has(id)).slice(0, room)); }}
      onClose={() => { setOpen(false); requestAnimationFrame(() => button.current?.focus()); }}/></PickerHost>}
  </>;
}
