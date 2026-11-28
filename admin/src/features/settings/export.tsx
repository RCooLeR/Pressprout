import {useState} from "react";
import {FormTable, FormTableRow, ScreenHeader} from "@rcooler/react-admin";
import type {ContentType} from "../../api";
import {useDeskLanguage, useMessages} from "../../desk-language";
import {deskHref} from "../../desk/router";
import {toolsMessages} from "./tools-messages";

// Tools › Export: the downloads the site already offers, in one place. A whole-site copy is a
// backup on the server; a WordPress-format (WXR) export does not exist yet.
export function ExportScreen({types, canEdit}: {types: readonly ContentType[]; canEdit: boolean}) {
  const t = useMessages(toolsMessages);
  const {locale} = useDeskLanguage();
  const sorted = [...types].sort((a, b) => a.label.localeCompare(b.label, locale));
  const [typeID, setTypeID] = useState(sorted[0]?.type_id ?? "");
  const selected = sorted.find(type => type.type_id === typeID) ?? sorted[0];
  return <main id="main" className="ps-main ps-tools-screen ps-export" lang={locale}>
    <ScreenHeader title={t("Export")}>
      <p className="ps-screen-lead">{t("Download parts of this site as files. A complete copy with media and themes is a backup taken on the server.")}</p>
    </ScreenHeader>
    <FormTable>
      <FormTableRow label={t("Content type and its fields")} description={t("The type's fields and settings as JSON, to recreate it on another Pressprout site.")}>
        {control => sorted.length === 0 ? <p>{t("No content types")}</p> : <div className="ps-inline-controls">
          <select {...control} className="form-select" aria-label={t("Content type")} value={selected?.type_id ?? ""} onChange={event => setTypeID(event.target.value)}>
            {sorted.map(type => <option key={type.type_id} value={type.type_id}>{type.label}</option>)}
          </select>
          {selected && <a className="rc-button" href={`/api/v1/types/${encodeURIComponent(selected.type_id)}/export`} download>{t("Download type")}</a>}
        </div>}
      </FormTableRow>
      {canEdit && <FormTableRow label={t("Selected articles")} description={t("Export chosen article revisions as a content package.")}>
        {() => <a className="rc-button" href={deskHref("packages")}>{t("Open content packages")}</a>}
      </FormTableRow>}
      <FormTableRow label={t("Missing paths")} description={t("Every retained missing path with its hits, as CSV.")}>
        {() => <a className="rc-button" href="/api/v1/reports/not-found.csv" download>{t("Download CSV")}</a>}
      </FormTableRow>
      <FormTableRow label={t("Your account")} description={t("What this site stores about your account, as JSON.")}>
        {() => <a className="rc-button" href="/api/v1/session/export" download>{t("Download account data")}</a>}
      </FormTableRow>
      <FormTableRow label={t("Whole site")} description={t("Take a backup on the server with pressprout backup. The Backups screen lists the bundles.")}>
        {() => <a className="rc-button" href={deskHref("tools/backups")}>{t("Open Backups")}</a>}
      </FormTableRow>
    </FormTable>
  </main>;
}
