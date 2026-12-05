import {can} from "../../api";
import {useState} from "react";
import type {MediaVersion, Session} from "../../api";
import {articleMessages} from "../../article-messages";
import {useMessages} from "../../desk-language";
import {MediaPicker} from "../media";
import {MediaThumbnail} from "../media/media-thumbnail";
import {editorMessages} from "./editor-messages";

// The Featured image box: "Set featured image" opens the media picker; a set image shows its
// thumbnail (operators see the private preview, editors the approved rendition or else the file
// type, as in the picker) and can be replaced or removed. The article stores only the version ID.

export function FeaturedImageBox({session, value, media, loading, failed, onRetry, locale, disabled, onChange}: {
  session: Session;
  /** The featured image version ID, or "" for none. */
  value: string;
  /** The version's details once loaded. */
  media?: MediaVersion;
  loading: boolean;
  failed: boolean;
  onRetry: () => void;
  /** The article's language: the picker shows the library alt text and caption in it. */
  locale: string;
  disabled: boolean;
  onChange: (versionID: string) => void;
}) {
  const t = useMessages(articleMessages);
  const e = useMessages(editorMessages);
  const [picking, setPicking] = useState(false);
  const name = media?.name ?? value;
  return <div className="ps-featured-content" role="group" aria-label={t("Featured image")}>
    {value ? <>
      <button type="button" className="ps-featured-preview" disabled={disabled} onClick={() => setPicking(true)}
        aria-label={e("Replace featured image: {name}", {name})}>
        {media ? <MediaThumbnail item={media} withPreview={can(session, "media")} showName={false}/>
          : <span className="ps-featured-placeholder">{loading ? e("Loading image details…") : failed ? e("Could not load image details") : e("Image unavailable")}</span>}
      </button>
      <p className="ps-featured-name"><bdi>{name}</bdi></p>
      {!disabled && <div className="ps-featured-actions">
        <button type="button" className="ps-link-button" onClick={() => setPicking(true)}>{e("Replace image")}</button>
        <button type="button" className="ps-link-button ps-danger-link" onClick={() => onChange("")}>{e("Remove featured image")}</button>
      </div>}
    </> : disabled ? <p className="ps-muted">{e("No featured image")}</p>
      : <button type="button" className="ps-featured-set" onClick={() => setPicking(true)}>{e("Set featured image")}</button>}
    {failed && <button type="button" onClick={onRetry}>{t("Retry featured image details")}</button>}
    {picking && <MediaPicker session={session} title={t("Featured image")} confirmLabel={e("Set featured image")} kind="image"
      locale={locale || undefined} initialSelection={value ? [value] : undefined}
      onSelect={picks => { const pick = picks[0]; if (pick) onChange(pick.version.version_id); setPicking(false); }}
      onClose={() => setPicking(false)}/>}
  </div>;
}
