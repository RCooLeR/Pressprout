import {ScreenHeader} from "@rcooler/react-admin";
import {useMessages} from "../desk-language";
import {deskShellMessages} from "../desk-shell-messages";
import {deskHref} from "./router";

// An address that names no screen, or one the reader's role cannot open.
export function UnavailableScreen() {
  const t = useMessages(deskShellMessages);
  return <main className="ps-main" id="main">
    <ScreenHeader title={t("This screen is not available")}>
      <p className="ps-muted">{t("The address may be out of date, or your role cannot open it.")}</p>
    </ScreenHeader>
    <a className="rc-page-action" href={deskHref("articles")}>{t("Go to Articles")}</a>
  </main>;
}
