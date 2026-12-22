import {ScreenHeader} from "@rcooler/react-admin";
import {translateMessage, useDeskLanguage, useMessages} from "../desk-language";
import {deskShellMessages} from "../desk-shell-messages";
import type {DeskScreen} from "./registry";
import {deskHref} from "./router";

// An address that names no screen, or one the reader's role cannot open. The link leads to the
// screen the desk opens for this reader.
export function UnavailableScreen({home}: {home: DeskScreen | undefined}) {
  const t = useMessages(deskShellMessages);
  const {locale} = useDeskLanguage();
  return <main className="ps-main" id="main">
    <ScreenHeader title={t("This screen is not available")}>
      <p className="ps-muted">{t("The address may be out of date, or your role cannot open it.")}</p>
    </ScreenHeader>
    {home && <a className="rc-page-action" href={deskHref(home.path)}>
      {home.id === "articles" ? t("Go to Articles") : translateMessage(locale, home.title.catalog, home.title.key, home.title.values)}
    </a>}
  </main>;
}
