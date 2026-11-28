// The live preview of a draft design: a sample article or archive drawn in the desk with the draft's
// colours, width, typeface, block order and shared parts. Styles are set through the DOM style
// object, which the desk's style-src 'self' policy allows; the public site is not framed.
import type {ReactNode} from "react";
import {useMessages} from "../../desk-language";
import type {BlockName, Design} from "./site-design-model";
import {blockOrder} from "./site-design-model";
import type {PartLocale} from "./site-design-parts";
import {themesMessages} from "./themes-messages";

export function SiteDesignPreview({draft, example, partLocale}: {draft: Design; example: "article" | "archive"; partLocale: PartLocale}) {
  const t = useMessages(themesMessages);
  const accent = {color: draft.accent};
  const headerCopy = draft.parts?.header_copy?.[partLocale]?.trim();
  const footerCopy = draft.parts?.footer_copy?.[partLocale]?.trim();
  const footerMenu = draft.parts?.menu?.placement === "footer";
  const blocks: Record<BlockName, ReactNode> = {
    identity: (draft.header !== "hidden" || !!headerCopy) && <>
      {draft.header !== "hidden" && <strong>{t("Field Journal")}</strong>}
      {draft.header === "title-tagline" && <p>{t("Notes from the garden")}</p>}
      {headerCopy && <p lang={partLocale}>{headerCopy}</p>}
    </>,
    navigation: <p style={accent}>{t("Home")} · {t("About")}</p>,
    breadcrumbs: <small style={accent}>{t("Home")} › {t("Read the journal")}</small>,
    title: <h4>{t(example === "article" ? "An early start" : "Field Journal")}</h4>,
    "reading-time": <small>{t("3 minute read")}</small>,
    "featured-image": <p className="ps-site-design-sample-image" style={{borderColor: draft.accent}}>{t("Featured image")}</p>,
    body: <p>{t("The first seeds went in as the sun came up.")}</p>,
    discussion: <strong>{t("Discussion")}</strong>,
    translations: <p style={accent}>English · Українська</p>,
    search: <p style={accent}>{t("Search")}</p>,
    results: <p>{t("An early start")}</p>,
    pagination: <p style={accent}>{t("Older articles")} →</p>,
  };
  const render = (block: BlockName) => blocks[block] && <div data-example-block={block} key={block}>{blocks[block]}</div>;
  return <div className="ps-site-design-sample" data-width={draft.width}
    style={{backgroundColor: draft.surface, color: draft.text, fontFamily: draft.font === "serif" ? "Georgia, serif" : "system-ui, sans-serif"}}>
    <header style={{borderColor: draft.accent}}>{blockOrder(draft, "header").filter(block => !footerMenu || block !== "navigation").map(render)}</header>
    <div className="ps-site-design-sample-body" data-example-template={example}>{blockOrder(draft, example).map(render)}</div>
    {(footerCopy || footerMenu) && <footer>
      {footerCopy && <p lang={partLocale}>{footerCopy}</p>}
      {footerMenu && render("navigation")}
    </footer>}
  </div>;
}
