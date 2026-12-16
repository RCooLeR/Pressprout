import {useState} from "react";
import {FormTable, FormTableRow, ScreenHeader} from "@rcooler/react-admin";
import type {ContentType} from "../../api";
import {DeskIcon} from "../../desk-icons";
import {useDeskLanguage, useMessages} from "../../desk-language";
import {deskHref} from "../../desk/router";
import {reusableSectionType} from "../../sections";
import {toolsMessages} from "./tools-messages";

// Tools › Export: the downloads the site already offers, in one place: the WordPress (WXR) export,
// a type's schema, content packages, reports and account data. A whole-site copy is a backup on
// the server.
export function ExportScreen({types, canEdit}: {types: readonly ContentType[]; canEdit: boolean}) {
  const t = useMessages(toolsMessages);
  const {locale} = useDeskLanguage();
  const sorted = [...types].sort((a, b) => a.label.localeCompare(b.label, locale));
  const [typeID, setTypeID] = useState(sorted[0]?.type_id ?? "");
  const typeLabel = (type: ContentType) => sorted.some(other => other !== type && other.label === type.label)
    ? `${type.label} (${type.namespace ? `${type.namespace}.${type.key}` : type.type_id})` : type.label;
  const selected = sorted.find(type => type.type_id === typeID) ?? sorted[0];
  const [wxrStatus, setWXRStatus] = useState("all");
  const [wxrType, setWXRType] = useState("");
  const wxrQuery = new URLSearchParams({status: wxrStatus, ...(wxrType ? {type_id: wxrType} : {})});
  return <main id="main" className="ps-main ps-tools-screen ps-export" lang={locale}>
    <ScreenHeader title={t("Export")}>
      <p className="ps-screen-lead">{t("Download parts of this site as files. A complete copy with media and themes is a backup taken on the server.")}</p>
    </ScreenHeader>
    <FormTable>
      <FormTableRow label={<span className="ps-inline-icon-heading"><DeskIcon name="fileExport" size={16}/><span>{t("WordPress (WXR)")}</span></span>} group
        description={t("Articles as a WordPress eXtended RSS file with categories, tags and image URLs, for WordPress or another Pressprout site. Published articles use their published revision.")}>
        {() => <div className="ps-inline-controls">
          <select className="form-select" aria-label={t("Which articles")} value={wxrStatus} onChange={event => setWXRStatus(event.target.value)}>
            <option value="all">{t("Published and drafts")}</option>
            <option value="publish">{t("Published only")}</option>
            <option value="draft">{t("Never published drafts")}</option>
          </select>
          <select className="form-select" aria-label={t("Content types to export")} value={wxrType} onChange={event => setWXRType(event.target.value)}>
            <option value="">{t("All content types")}</option>
            {sorted.filter(type => type.key !== reusableSectionType).map(type =>
              <option key={type.type_id} value={type.type_id}>{typeLabel(type)}</option>)}
          </select>
          <a className="rc-button" href={`/api/v1/export/wordpress?${wxrQuery}`} download>{t("Download WXR")}</a>
        </div>}
      </FormTableRow>
      <FormTableRow label={<span className="ps-inline-icon-heading"><DeskIcon name="types" size={16}/><span>{t("Content type and its fields")}</span></span>} description={t("The type's fields and settings as JSON, to recreate it on another Pressprout site.")}>
        {control => sorted.length === 0 ? <p>{t("No content types")}</p> : <div className="ps-inline-controls">
          <select {...control} className="form-select" aria-label={t("Content type")} value={selected?.type_id ?? ""} onChange={event => setTypeID(event.target.value)}>
            {sorted.map(type => <option key={type.type_id} value={type.type_id}>{typeLabel(type)}</option>)}
          </select>
          {selected && <a className="rc-button" href={`/api/v1/types/${encodeURIComponent(selected.type_id)}/export`} download>{t("Download type")}</a>}
        </div>}
      </FormTableRow>
      {canEdit && <FormTableRow label={<span className="ps-inline-icon-heading"><DeskIcon name="packages" size={16}/><span>{t("Selected articles")}</span></span>} description={t("Export chosen article revisions as a content package.")}>
        {() => <a className="rc-button" href={deskHref("packages")}>{t("Open content packages")}</a>}
      </FormTableRow>}
      <FormTableRow label={<span className="ps-inline-icon-heading"><DeskIcon name="alertTriangle" size={16}/><span>{t("Missing paths")}</span></span>} description={t("Every retained missing path with its hits, as CSV.")}>
        {() => <a className="rc-button" href="/api/v1/reports/not-found.csv" download>{t("Download CSV")}</a>}
      </FormTableRow>
      <FormTableRow label={<span className="ps-inline-icon-heading"><DeskIcon name="users" size={16}/><span>{t("Your account")}</span></span>} description={t("What this site stores about your account, as JSON.")}>
        {() => <a className="rc-button" href="/api/v1/session/export" download>{t("Download account data")}</a>}
      </FormTableRow>
      <FormTableRow label={<span className="ps-inline-icon-heading"><DeskIcon name="backup" size={16}/><span>{t("Whole site")}</span></span>} description={t("Take a backup on the server with pressprout backup. The Backups screen lists the bundles.")}>
        {() => <a className="rc-button" href={deskHref("tools/backups")}>{t("Open Backups")}</a>}
      </FormTableRow>
    </FormTable>
  </main>;
}
