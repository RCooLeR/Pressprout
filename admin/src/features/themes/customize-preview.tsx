// The live sample of a customization: an article drawn in the desk with the token values the theme
// most likely uses for its page, text, accents, links, fonts and width, plus every token's custom
// property for themes whose keys the sample does not know. Styles go through the DOM style object,
// which the desk's style-src 'self' policy allows; the public site is not framed.
import type {CSSProperties} from "react";
import {useMessages} from "../../desk-language";
import type {SampleRoles, TokenValues} from "./customize-model";
import {normalizeTokenValue, tokenProperties, validTokenValue} from "./customize-model";
import type {ThemeToken} from "./themes-api";
import {themesMessages} from "./themes-messages";

export function CustomizePreview({tokens, values, roles}: {tokens: readonly ThemeToken[]; values: TokenValues; roles: SampleRoles}) {
  const t = useMessages(themesMessages);
  const value = (key?: string) => {
    const token = tokens.find(candidate => candidate.key === key);
    if (!token) return undefined;
    const normalized = normalizeTokenValue(token, values[token.key] ?? token.value);
    return validTokenValue(token, normalized) ? normalized : token.value;
  };
  const page: CSSProperties = {
    ...(tokenProperties(tokens, values) as CSSProperties),
    backgroundColor: value(roles.surface), color: value(roles.text), fontFamily: value(roles.bodyFont),
  };
  const accent = value(roles.accent);
  return <div className="ps-customize-sample" style={page}>
    <div className="ps-customize-sample-page" style={{maxWidth: value(roles.measure)}}>
      <p className="ps-customize-sample-nav" style={{color: value(roles.link) ?? accent}}>{t("Home")} · {t("About")}</p>
      <h4 style={{fontFamily: value(roles.headingFont), borderColor: accent}}>{t("An early start")}</h4>
      <p className="ps-customize-sample-meta" style={{color: value(roles.muted)}}>{t("3 minute read")}</p>
      <p>{t("The first seeds went in as the sun came up.")}{" "}
        <span className="ps-customize-sample-link" style={{color: value(roles.link) ?? accent}}>{t("Read the journal")}</span></p>
      <blockquote style={{borderColor: accent}}>{t("Notes from the garden")}</blockquote>
    </div>
    <ul className="ps-customize-swatches" aria-label={t("Colour tokens")}>
      {tokens.filter(token => token.type === "color").map(token => <li key={token.key}>
        <span className="ps-customize-swatch" style={{backgroundColor: value(token.key)}} aria-hidden="true"/>
        <span>{token.label}</span>
      </li>)}
    </ul>
  </div>;
}
