import {useId} from "react";
import {FormTable, FormTableRow} from "@rcooler/react-admin";
import type {ContentType, MediaVersion, Session} from "../../api";
import {useMessages} from "../../desk-language";
import {SEOImageField} from "./image-field";
import {applyPattern, byteLength, charLength, defaultTitleSeparator, limits, normalizedRobots, robotsDirectives, schemaTypes, titleSeparators, verificationIssue, verificationServices} from "./seo-api";
import {emptyTypeDraft} from "./seo-api";
import type {DraftIssues, SEODraft, TypeDraft, VerificationService} from "./seo-api";
import {seoMessages} from "./seo-messages";

type Translate = ReturnType<typeof useMessages<typeof seoMessages>>;
export type TextKey = Exclude<keyof SEODraft, "types" | "verification">;

export interface TabProps {
  draft: SEODraft;
  issues: DraftIssues;
  pending: boolean;
  update: (key: TextKey, value: string) => void;
}

const issueText = (t: Translate, issue: string | undefined, limit?: number) =>
  issue ? <span role="status">{t(issue as Parameters<Translate>[0], limit === undefined ? undefined : {limit})}</span> : undefined;

function TextRow({label, description, field, limit, issue, multiline, placeholder, props}: {
  label: string; description?: string; field: TextKey; limit: number; issue?: string; multiline?: boolean; placeholder?: string; props: TabProps;
}) {
  const t = useMessages(seoMessages);
  const value = props.draft[field];
  return <FormTableRow label={label} error={issueText(t, issue, limit)} description={<>
    {description && <span>{description}</span>}
    {description && " · "}
    <span className="ps-seo-count">{t("{used} of {limit} characters", {used: charLength(value), limit})}</span>
  </>}>
    {control => multiline ?
      <textarea {...control} className="form-control ps-seo-text" rows={3} value={value} placeholder={placeholder} disabled={props.pending}
        onChange={event => props.update(field, event.target.value)}/> :
      <input {...control} className="form-control ps-seo-text" type="text" value={value} placeholder={placeholder} disabled={props.pending}
        onChange={event => props.update(field, event.target.value)}/>}
  </FormTableRow>;
}

// General: the site-wide title pattern with its separator and the search description, the
// fallbacks of every article without its own search title or description and of every type
// without its own defaults.
export function GeneralTab(props: TabProps) {
  const t = useMessages(seoMessages);
  const id = useId();
  const example = t("Planting a rain garden"), site = t("Garden Commons");
  const separator = props.draft.title_separator;
  const custom = !!separator && !(titleSeparators as readonly string[]).includes(separator);
  return <FormTable className="ps-seo-form">
    <TextRow props={props} field="title_pattern" label={t("Title pattern")} limit={limits.title} issue={props.issues.title_pattern}
      placeholder="{title} {sep} {site}"
      description={t("The search title of articles without their own. {title} is the article title, {site} the site title in the page's language and {sep} the separator. Example: {example}",
        {example: applyPattern(props.draft.title_pattern || "{title} {sep} {site}", example, site, separator)})}/>
    <FormTableRow group label={t("Separator")} error={issueText(t, props.issues.title_separator)}
      description={t("Replaces {sep} in title patterns. Without a site title, {site} and the separators beside it are left out.")}>
      {control => <div className="ps-seo-separators" role="radiogroup" aria-describedby={control["aria-describedby"]}>
        {titleSeparators.map(option => <label key={option} className="ps-seo-separator">
          <input type="radio" name={`${id}-separator`} checked={(separator || defaultTitleSeparator) === option && !custom} disabled={props.pending}
            onChange={() => props.update("title_separator", option === defaultTitleSeparator ? "" : option)}/>
          <span>{option}</span>
        </label>)}
        <label className="ps-seo-separator is-custom">
          <span>{t("Custom")}</span>
          <input type="text" className="form-control" maxLength={8} value={custom ? separator : ""} disabled={props.pending}
            aria-label={t("Custom separator")} onChange={event => props.update("title_separator", event.target.value)}/>
        </label>
      </div>}
    </FormTableRow>
    <TextRow props={props} field="description" label={t("Default search description")} limit={limits.description} multiline
      issue={props.issues.description} description={t("Used by articles without their own search description.")}/>
  </FormTable>;
}

// Titles & Meta: per content type, like Rank Math's post type settings: a title pattern and
// description falling back to General, robots directives and the structured data type.
export function TitlesTab({types, ...props}: TabProps & {types: ContentType[]; setType: (key: string, change: Partial<TypeDraft>) => void}) {
  const t = useMessages(seoMessages);
  const tableId = useId();
  const known = new Set(types.map(type => type.key));
  const rows = [
    ...types.map(type => ({key: type.key, label: type.label, registered: true})),
    ...Object.keys(props.draft.types).filter(key => !known.has(key)).sort().map(key => ({key, label: key, registered: false})),
  ];
  const example = t("Planting a rain garden"), site = t("Garden Commons");
  const robotsLabels = {noindex: t("No index"), nofollow: t("No follow"), noarchive: t("No archive"), nosnippet: t("No snippet"),
    noimageindex: t("No image index")} as const;
  return <div className="ps-seo-titles">
    <p className="ps-seo-intro">{t("Per content type. Empty fields use the General tab. An article's own search title and description always win.")}</p>
    {rows.length === 0 ? <p>{t("No content types yet.")}</p> : <div className="ps-seo-table-wrap">
      <table className="ps-seo-table" aria-describedby={`${tableId}-note`}>
        <thead><tr><th scope="col">{t("Content type")}</th><th scope="col">{t("Title pattern")}</th><th scope="col">{t("Default search description")}</th>
          <th scope="col">{t("Robots and schema")}</th></tr></thead>
        <tbody>{rows.map(row => {
          const entry = props.draft.types[row.key] ?? emptyTypeDraft();
          const schemaId = `${tableId}-${row.key}-schema`;
          const issue = props.issues.types[row.key];
          const patternId = `${tableId}-${row.key}-pattern`, descriptionId = `${tableId}-${row.key}-description`;
          return <tr key={row.key}>
            <th scope="row">{row.label}<span className="ps-seo-key">{row.registered ? row.key : t("{key} (no longer registered)", {key: row.key})}</span></th>
            <td>
              <label className="ps-seo-cell-label" htmlFor={patternId}>{t("Title pattern for {type}", {type: row.label})}</label>
              <input id={patternId} className="form-control ps-seo-text" type="text" value={entry.title_pattern} disabled={props.pending}
                placeholder={props.draft.title_pattern || "{title}"} aria-invalid={issue?.title_pattern ? true : undefined}
                aria-describedby={issue?.title_pattern ? `${patternId}-issue` : undefined}
                onChange={event => props.setType(row.key, {title_pattern: event.target.value})}/>
              {issue?.title_pattern ? <p id={`${patternId}-issue`} className="ps-seo-issue">{issueText(t, issue.title_pattern, limits.title)}</p> :
                entry.title_pattern.trim() && <p className="ps-seo-example">{t("Example: {example}", {example: applyPattern(entry.title_pattern, example, site, props.draft.title_separator)})}</p>}
            </td>
            <td>
              <label className="ps-seo-cell-label" htmlFor={descriptionId}>{t("Default search description for {type}", {type: row.label})}</label>
              <input id={descriptionId} className="form-control ps-seo-text" type="text" value={entry.description} disabled={props.pending}
                placeholder={props.draft.description ? t("The site's default description") : ""} aria-invalid={issue?.description ? true : undefined}
                aria-describedby={issue?.description ? `${descriptionId}-issue` : undefined}
                onChange={event => props.setType(row.key, {description: event.target.value})}/>
              {issue?.description && <p id={`${descriptionId}-issue`} className="ps-seo-issue">{issueText(t, issue.description, limits.description)}</p>}
            </td>
            <td>
              <fieldset className="ps-seo-robots">
                <legend className="ps-seo-cell-label">{t("Robots for {type}", {type: row.label})}</legend>
                {robotsDirectives.map(directive => <label key={directive} className="ps-seo-check">
                  <input type="checkbox" className="form-check-input" checked={entry.robots[directive]} disabled={props.pending}
                    onChange={event => props.setType(row.key, {robots: {...entry.robots, [directive]: event.target.checked}})}/>
                  <span>{robotsLabels[directive]}</span>
                </label>)}
              </fieldset>
              {entry.robots.noindex && <p className="ps-seo-example">{t("Kept out of sitemaps, feeds and language alternates.")}</p>}
              <label className="ps-seo-schema-label" htmlFor={schemaId}>{t("Schema type")}</label>
              <select id={schemaId} className="form-select ps-seo-schema" value={entry.schema_type} disabled={props.pending}
                aria-label={t("Schema type for {type}", {type: row.label})}
                onChange={event => props.setType(row.key, {schema_type: event.target.value as TypeDraft["schema_type"]})}>
                <option value="">{t("Article (default)")}</option>
                {schemaTypes.filter(schema => schema !== "Article").map(schema => <option key={schema} value={schema}>{schema === "WebPage" ? t("Web page (no article markup)") : schema}</option>)}
              </select>
            </td>
          </tr>;
        })}</tbody>
      </table>
    </div>}
    <p id={`${tableId}-note`} className="ps-seo-note">{t("Category and tag archives keep their archive title for now.")}</p>
  </div>;
}

// Webmaster tools: verification codes, written as meta tags into every public article and archive.
export function WebmasterTab({setVerification, ...props}: TabProps & {setVerification: (service: VerificationService, value: string) => void}) {
  const t = useMessages(seoMessages);
  return <FormTable className="ps-seo-form">
    {verificationServices.map(service => {
      const value = props.draft.verification[service.key] ?? "";
      const issue = verificationIssue(value);
      return <FormTableRow key={service.key} label={service.label} error={issueText(t, issue)}
        description={<>{t("Paste the verification code or the whole meta tag.")} <code>{`<meta name="${service.meta}">`}</code></>}>
        {control => <input {...control} className="form-control ps-seo-text" type="text" value={value} disabled={props.pending}
          autoComplete="off" spellCheck={false} onChange={event => setVerification(service.key, event.target.value)}/>}
      </FormTableRow>;
    })}
  </FormTable>;
}

// robots.txt: the site's own rules; the public file adds the sitemap addresses after them.
export function RobotsTab({publicOrigin, ...props}: TabProps & {publicOrigin: string}) {
  const t = useMessages(seoMessages);
  const id = useId();
  const origin = /^https?:\/\//i.test(publicOrigin) ? publicOrigin.replace(/\/$/, "") : "";
  const rules = normalizedRobots(props.draft.robots_txt) || "User-agent: *\nDisallow:";
  return <div className="ps-seo-robots-tab">
    <FormTable className="ps-seo-form">
      <FormTableRow label={t("Rules")} error={issueText(t, props.issues.robots_txt, limits.robots)}
        description={<>{t("Empty uses the default robots rules. Sitemap lines are added after your rules.")}{" "}
          <span className="ps-seo-count">{t("{used} of {limit} bytes", {used: byteLength(props.draft.robots_txt), limit: limits.robots})}</span></>}>
        {control => <textarea {...control} className="form-control ps-seo-robots-text" rows={10} value={props.draft.robots_txt} disabled={props.pending}
          spellCheck={false} placeholder={"User-agent: *\nDisallow:"} onChange={event => props.update("robots_txt", event.target.value)}/>}
      </FormTableRow>
    </FormTable>
    <section className="ps-seo-robots-preview" aria-labelledby={`${id}-preview`}>
      <h2 id={`${id}-preview`}>{t("Served file")}</h2>
      <pre>{rules}{"\n\n"}{t("Sitemap: {address}", {address: (origin || "https://example.com") + "/sitemap.xml"})}</pre>
      {origin && <p><a href={origin + "/robots.txt"} target="_blank" rel="noopener noreferrer">{t("Open the saved robots.txt")}</a></p>}
    </section>
  </div>;
}

interface ImageProps {session: Session; summaries: Map<string, MediaVersion>; chooseImage: (key: "social_image" | "organization_logo", id: string, version?: MediaVersion) => void}

// Social: Open Graph and X defaults for articles without their own social values.
export function SocialTab({session, summaries, chooseImage, ...props}: TabProps & ImageProps) {
  const t = useMessages(seoMessages);
  return <FormTable className="ps-seo-form">
    <TextRow props={props} field="social_title" label={t("Default social title")} limit={limits.title} issue={props.issues.social_title}
      description={t("The Open Graph and X title of articles without their own social title. Empty: the search title.")}/>
    <TextRow props={props} field="social_description" label={t("Default social description")} limit={limits.description} multiline
      issue={props.issues.social_description} description={t("Empty: the search description.")}/>
    <FormTableRow group label={t("Default social image")} error={issueText(t, props.issues.social_image)}
      description={t("Shared links show it when an article has no featured image. Only images with a public rendition can be shown: turn it on for the image version in the media library.")}>
      {control => <SEOImageField session={session} title={t("Default social image")} value={props.draft.social_image}
        summary={summaries.get(props.draft.social_image)} describedBy={control["aria-describedby"]} disabled={props.pending}
        onChange={(id, version) => chooseImage("social_image", id, version)}/>}
    </FormTableRow>
    <FormTableRow label={t("X username")} error={issueText(t, props.issues.x_username)}
      description={t("Adds twitter:site to every article. Letters, digits and underscores, up to 15.")}>
      {control => <span className="ps-seo-prefix"><span aria-hidden="true">@</span>
        <input {...control} className="form-control" type="text" value={props.draft.x_username.replace(/^@/, "")} disabled={props.pending}
          autoComplete="off" spellCheck={false} onChange={event => props.update("x_username", event.target.value)}/></span>}
    </FormTableRow>
  </FormTable>;
}

// Schema: the organization behind the site, as the publisher of articles in structured data.
export function SchemaTab({session, summaries, chooseImage, ...props}: TabProps & ImageProps) {
  const t = useMessages(seoMessages);
  return <FormTable className="ps-seo-form">
    <TextRow props={props} field="organization_name" label={t("Organization name")} limit={limits.name} issue={props.issues.organization}
      description={t("Articles name it as their publisher in structured data. Enter it with the address.")}/>
    <FormTableRow label={t("Organization address")} error={issueText(t, props.issues.organization_url)}
      description={t("Its https:// home page, without a query or fragment.")}>
      {control => <input {...control} className="form-control ps-seo-text" type="url" inputMode="url" value={props.draft.organization_url}
        placeholder="https://" disabled={props.pending} onChange={event => props.update("organization_url", event.target.value)}/>}
    </FormTableRow>
    <FormTableRow group label={t("Logo")} error={issueText(t, props.issues.organization_logo)}
      description={t("Shown in search results for the organization. Needs a public rendition, like the social image.")}>
      {control => <SEOImageField session={session} title={t("Logo")} value={props.draft.organization_logo}
        summary={summaries.get(props.draft.organization_logo)} describedBy={control["aria-describedby"]} disabled={props.pending}
        onChange={(id, version) => chooseImage("organization_logo", id, version)}/>}
    </FormTableRow>
    <FormTableRow label={t("Social profiles")} error={issueText(t, props.issues.same_as)}
      description={t("The organization's profiles on other sites, one https:// address per line, up to 10.")}>
      {control => <textarea {...control} className="form-control ps-seo-text" rows={4} value={props.draft.same_as} disabled={props.pending}
        spellCheck={false} onChange={event => props.update("same_as", event.target.value)}/>}
    </FormTableRow>
  </FormTable>;
}
