import {useState} from "react";
import type {MediaVersion, Session} from "../../api";
import {useMessages} from "../../desk-language";
import {MediaPicker} from "../media";
import {seoMessages} from "./seo-messages";

// One SEO image (default social image, organization logo): the chosen version's name and whether
// its public rendition is on, with Choose/Change and Remove. Public pages can show only versions
// with a public rendition, which an operator turns on per version in the media library.
export function SEOImageField({session, title, value, summary, describedBy, disabled, onChange}: {
  session: Session; title: string; value: string; summary?: MediaVersion; describedBy?: string; disabled?: boolean;
  onChange: (id: string, version?: MediaVersion) => void;
}) {
  const t = useMessages(seoMessages);
  const [picking, setPicking] = useState(false);
  return <div className="ps-seo-image" aria-describedby={describedBy}>
    {value ? <div className="ps-seo-image-chosen">
      <span className="ps-seo-image-name">{summary?.name ?? t("Chosen image")}</span>
      {summary && (summary.featured_rendition ?
        <span className="ps-seo-tag ps-seo-tag-ok">{t("Public rendition on")}</span> :
        <span className="ps-seo-tag ps-seo-tag-warn">{t("Public rendition off")}</span>)}
    </div> : <p className="ps-seo-image-empty">{t("No image chosen.")}</p>}
    <div className="ps-actions">
      <button type="button" className="rc-button" disabled={disabled} onClick={() => setPicking(true)}
        aria-label={`${value ? t("Change image") : t("Choose image")}: ${title}`}>{value ? t("Change image") : t("Choose image")}</button>
      {value && <button type="button" className="rc-button" disabled={disabled} onClick={() => onChange("")}
        aria-label={`${t("Remove")}: ${title}`}>{t("Remove")}</button>}
    </div>
    {picking && <MediaPicker session={session} title={title} confirmLabel={t("Use this image")} kind="image" rasterOnly
      initialSelection={value ? [value] : undefined}
      onClose={() => setPicking(false)}
      onSelect={picks => {
        setPicking(false);
        const pick = picks[0];
        if (pick) onChange(pick.version.version_id, pick.version);
      }}/>}
  </div>;
}
