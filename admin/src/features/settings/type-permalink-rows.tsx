import {FormTableRow} from "@rcooler/react-admin";
import type {ContentType, SiteLanguages, TypeSettings} from "../../api";
import {useMessages} from "../../desk-language";
import {defaultPathTemplate, exampleLanguages, expandPathTemplate, pathTemplatePresets, pathTemplateTokens, publicPathDisplay, typeArchivePath, validArchiveSlug, validPathTemplate} from "./permalinks";
import {permalinksMessages} from "./permalinks-messages";

// The archive and permalink rows of a content type's settings (Content types › Edit type and
// Settings › Permalinks). Turning the archive off or changing its slug moves public addresses:
// the server keeps a 308 redirect from the old slug and refreshes cached pages.

export function TypePermalinkRows({type, draft, onChange, disabled, languages}: {
  type: ContentType; draft: TypeSettings; onChange: (changes: Partial<TypeSettings>) => void; disabled?: boolean;
  /** The host's languages: addresses are shown in the default language and in one other. */
  languages?: SiteLanguages;
}) {
  const t = useMessages(permalinksMessages);
  const enabled = !draft.archive_disabled;
  const slug = draft.archive_slug ?? "";
  const template = draft.path_template ?? "";
  const slugValid = validArchiveSlug(slug);
  const templateValid = validPathTemplate(template);
  // The default language has no prefix; each other language adds its code.
  const {main, other} = exampleLanguages(languages);
  const both = (address: (locale: string) => string) => [main, ...(other ? [other] : [])].map(address).filter(Boolean).join(" · ");
  const current = both(locale => typeArchivePath({...type, settings: draft}, locale, main, languages));
  const example = templateValid ? both(locale => {
    const inside = expandPathTemplate(template, {locale, defaultLocale: main, slug: "sample", typeKey: type.key,
      base: slug, date: new Date(Date.UTC(2026, 10, 28))});
    return inside && languages ? publicPathDisplay(inside, languages) : inside;
  }) : "";
  const listID = `type-path-templates-${type.type_id}`;
  return <>
    <FormTableRow label={t("Archive")} group disabled={disabled}
      description={current ? t("Readers find it at {path}.", {path: current}) : t("Readers get “page not found” at the archive address. Articles keep their own paths.")}>
      {() => <label className="ps-settings-check">
        <input type="checkbox" className="form-check-input" checked={enabled}
          onChange={event => onChange(event.target.checked ? {archive_disabled: undefined} : {archive_disabled: true, archive_slug: undefined})}/>
        <span>{t("List this type's published articles on an archive page")}</span>
      </label>}
    </FormTableRow>
    <FormTableRow label={t("Archive slug")}
      description={slug
        ? t("Leave empty for the fixed address under /_pressprout/. A changed slug redirects the old address (308).")
        : t("Currently using legacy /_pressprout/… address. Set an archive slug such as {slug} for clean public URLs (old links redirect with 308).", {slug: type.key === "post" ? "posts" : type.key})}
      error={slugValid ? undefined : <span role="status">{t("Use a path such as books or library/books, without slashes at either end.")}</span>}>
      {control => <div className="ps-settings-prefixed">
        <span className="ps-settings-prefix" aria-hidden="true">/</span>
        <input {...control} className="form-control ps-settings-slug" value={slug} disabled={disabled || !enabled} spellCheck={false}
          placeholder={type.key === "post" ? "posts" : type.key} onChange={event => onChange({archive_slug: event.target.value.trim() || undefined})}/>
        {enabled && !slug && <button type="button" className="rc-button" disabled={disabled}
          onClick={() => onChange({archive_slug: type.key === "post" ? "posts" : type.key})}>
          {t("Use {path}", {path: `/${type.key === "post" ? "posts" : type.key}`})}
        </button>}
      </div>}
    </FormTableRow>
    <FormTableRow label={t("Permalink template")}
      description={<>{t("Suggests where new articles are published, in the Publish box and in imports. Published articles keep their paths.")}{" "}
        <span className="ps-muted">{t("Placeholders: {tokens}.", {tokens: pathTemplateTokens.join(" ")})}</span>
        {example && <><br/><span className="ps-settings-example">{t("Example: {path}", {path: example})}</span></>}</>}
      error={templateValid ? undefined : <span role="status">{t("Use a template that starts with /{locale}/ and contains {slug} once.")}</span>}>
      {control => <>
        <input {...control} className="form-control ps-settings-template" value={template} list={listID} disabled={disabled} spellCheck={false}
          placeholder={defaultPathTemplate} onChange={event => onChange({path_template: event.target.value.trim() || undefined})}/>
        <datalist id={listID}>{pathTemplatePresets.map(preset => <option key={preset.template} value={preset.template}>{t(preset.label)}</option>)}</datalist>
      </>}
    </FormTableRow>
  </>;
}
