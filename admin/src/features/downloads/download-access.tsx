import {useDeskLanguage, useMessages} from "../../desk-language";
import {deskHref} from "../../desk/router";
import {downloadState, formatCount, formatDownloadDate} from "./download-format";
import type {DownloadDetail} from "./downloads-api";
import {downloadsMessages} from "./downloads-messages";
import {Badge} from "./ui/badge";
import {FactList} from "./ui/fact-list";

// The sidebar's Status box: what the package stores, with revoking as its one change.

export function DownloadStatus({detail, revoking, onRevoke}: {detail: DownloadDetail; revoking: boolean; onRevoke: () => void}) {
  const t = useMessages(downloadsMessages);
  const {locale} = useDeskLanguage();
  const state = downloadState(detail);
  return <div className="ps-dl-box">
    <FactList facts={[
      {key: "state", term: t("State"), value: <Badge tone={state === "active" ? "ok" : state === "expired" ? "warn" : "off"}>
        {state === "revoked" ? t("Revoked") : state === "expired" ? t("Expired") : t("Active")}</Badge>},
      {key: "expires", term: t("Expires"), value: detail.expires_at
        ? <time dateTime={detail.expires_at}>{formatDownloadDate(detail.expires_at, locale)}</time> : t("No expiry")},
      {key: "availability", term: t("Availability"), value: detail.content_id
        ? <span title={detail.content_id}>{t("While its article stays public")}</span> : t("Any time")},
      {key: "downloads", term: t("Downloads"), value: formatCount(detail.transfers, locale)},
      {key: "grants", term: t("Grants issued"), value: formatCount(detail.grants_issued, locale)},
    ]}/>
    <div className="ps-dl-box-actions">
      {!detail.revoked && <button type="button" className="ps-dl-danger-link" disabled={revoking} onClick={onRevoke}>{t("Revoke download")}</button>}
      <a className="rc-button" href={deskHref("downloads/logs", {package: detail.package_id})}>{t("View log")}</a>
    </div>
  </div>;
}
