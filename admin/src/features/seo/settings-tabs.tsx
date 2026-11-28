import {useId} from "react";
import {FormTable, FormTableRow} from "@rcooler/react-admin";
import type {ContentType, MediaVersion, Session} from "../../api";
import {useMessages} from "../../desk-language";
import {SEOImageField} from "./image-field";
import {applyPattern, byteLength, limits} from "./seo-api";
import type {DraftIssues, SEODraft} from "./seo-api";
import {seoMessages} from "./seo-messages";

type Translate = ReturnType<typeof useMessages<typeof seoMessages>>;
type TextKey = Exclude<keyof SEODraft, "types">;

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
    {description && <span>{description} </span>}
    <span className="ps-seo-count">{t("{used} of {limit} bytes", {used: byteLength(value), limit})}</span>
  </>}>
    {control => multiline ?
      <textarea {...control} className="form-control ps-seo-text" rows={3} value={value} placeholder={placeholder} disabled={props.pending}
        onChange={event => props.update(field, event.target.value)}/> :
      <input {...control} className="form-control ps-seo-text" type="text" value={value} placeholder={placeholder} disabled={props.pending}
        onChange={event => props.update(field, event.target.value)}/>}
  </FormTableRow>;
}

// General: the site-wide title pattern and search description, the fallbacks of every article
// without its own search title or description and of every type without its own defaults.
export function GeneralTab(props: TabProps) {
  const t = useMessages(seoMessages);
  const example = t("Planting a rain garden");
  return <FormTable className="ps-seo-form">
    <TextRow props={props} field="title_pattern" label={t("Title pattern")} limit={limits.title} issue={props.issues.title_pattern}
      placeholder="{title} | Garden Commons"
      description={t("The search title of articles without their own. Write {title} where the article title goes. Example: {example}",
        {example: applyPattern(props.draft.title_pattern, example)})}/>
    <TextRow props={props} field="description" label={t("Default search description")} limit={limits.description} multiline
      issue={props.issues.description} description={t("Used by articles without their own search description.")}/>
  </FormTable>;
}

// Titles & Meta: a title pattern and description per content type, falling back to General.
export function TitlesTab({types, ...props}: TabProps & {types: ContentType[]; setType: (key: string, member: "title_pattern" | "description", value: string) => void}) {
  const t = useMessages(seoMessages);
  const tableId = useId();
  const known = new Set(types.map(type => type.key));
  const rows = [
    ...types.map(type => ({key: type.key, label: type.label, registered: true})),
    ...Object.keys(props.draft.types).filter(key => !known.has(key)).sort().map(key => ({key, label: key, registered: false})),
  ];
  const example = t("Planting a rain garden");
  return <div className="ps-seo-titles">
    <p className="ps-seo-intro">{t("Per content type. Empty fields use the General tab. An article's own search title and description always win.")}</p>
    {rows.length === 0 ? <p>{t("No content types yet.")}</p> : <div className="ps-seo-table-wrap">
      <table className="ps-seo-table" aria-describedby={`${tableId}-note`}>
        <thead><tr><th scope="col">{t("Content type")}</th><th scope="col">{t("Title pattern")}</th><th scope="col">{t("Default search description")}</th></tr></thead>
        <tbody>{rows.map(row => {
          const entry = props.draft.types[row.key] ?? {title_pattern: "", description: ""};
          const issue = props.issues.types[row.key];
          const patternId = `${tableId}-${row.key}-pattern`, descriptionId = `${tableId}-${row.key}-description`;
          return <tr key={row.key}>
            <th scope="row">{row.label}<span className="ps-seo-key">{row.registered ? row.key : t("{key} (no longer registered)", {key: row.key})}</span></th>
            <td>
              <label className="ps-seo-cell-label" htmlFor={patternId}>{t("Title pattern for {type}", {type: row.label})}</label>
              <input id={patternId} className="form-control ps-seo-text" type="text" value={entry.title_pattern} disabled={props.pending}
                placeholder={props.draft.title_pattern || "{title}"} aria-invalid={issue?.title_pattern ? true : undefined}
                aria-describedby={issue?.title_pattern ? `${patternId}-issue` : undefined}
                onChange={event => props.setType(row.key, "title_pattern", event.target.value)}/>
              {issue?.title_pattern ? <p id={`${patternId}-issue`} className="ps-seo-issue">{issueText(t, issue.title_pattern, limits.title)}</p> :
                entry.title_pattern.trim() && <p className="ps-seo-example">{t("Example: {example}", {example: applyPattern(entry.title_pattern, example)})}</p>}
            </td>
            <td>
              <label className="ps-seo-cell-label" htmlFor={descriptionId}>{t("Default search description for {type}", {type: row.label})}</label>
              <input id={descriptionId} className="form-control ps-seo-text" type="text" value={entry.description} disabled={props.pending}
                placeholder={props.draft.description ? t("The site's default description") : ""} aria-invalid={issue?.description ? true : undefined}
                aria-describedby={issue?.description ? `${descriptionId}-issue` : undefined}
                onChange={event => props.setType(row.key, "description", event.target.value)}/>
              {issue?.description && <p id={`${descriptionId}-issue`} className="ps-seo-issue">{issueText(t, issue.description, limits.description)}</p>}
            </td>
          </tr>;
        })}</tbody>
      </table>
    </div>}
    <p id={`${tableId}-note`} className="ps-seo-note">{t("Category and tag archives keep their archive title for now.")}</p>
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
