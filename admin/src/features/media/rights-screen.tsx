// Media rights at /admin/media/rights. Operators find expiring terms across the private library
// and open a version's rights or usage in the library's attachment details; reviewers without
// library access see the editorial report of draft, scheduled and public occurrences.
import {can} from "../../api";
import {ScreenHeader} from "@rcooler/react-admin";
import type {DeskScreenContext} from "../../desk/registry";
import {deskHref, navigate} from "../../desk/router";
import {useDeskLanguage, useMessages} from "../../desk-language";
import {MediaExpiryReport} from "./media-rights";
import {mediaMessages} from "./media-messages";

export function MediaRightsScreen({session, articles}: DeskScreenContext) {
  const t = useMessages(mediaMessages);
  const {locale} = useDeskLanguage();
  if (!can(session, "media")) {
    return <main className="ps-main ps-media-rights-screen" id="main">
      <MediaExpiryReport onOpen={id => articles.open(id)} canEdit={can(session, "content")} canPublish={can(session, "publish")}/>
    </main>;
  }
  const show = (item: {file_id?: string; version_id: string; territory: string}, tab: "rights" | "usage") => {
    if (item.file_id) navigate(deskHref("media", {item: item.file_id, version: item.version_id, tab, territory: item.territory}));
  };
  return <main className="ps-main ps-media-rights-screen" id="main" lang={locale}>
    <ScreenHeader title={t("Media rights")}/>
    <MediaExpiryReport open={item => show(item, "rights")} usage={item => show(item, "usage")}/>
  </main>;
}
