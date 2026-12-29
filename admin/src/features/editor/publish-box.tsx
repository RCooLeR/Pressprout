import type {FormEvent, ReactNode} from "react";
import type {Article} from "../../api";
import {articleMessages} from "../../article-messages";
import {useDeskLanguage, useMessages} from "../../desk-language";
import {PathSuggestion} from "../settings/path-suggestion";
import {editorMessages} from "./editor-messages";
import {UnpreparedPicturesNote} from "./unprepared-pictures";

// The Publish box of the classic edit screen: save and preview on top, then one row each for
// status, visibility (with the publication password of a private edition), address, schedule
// and revisions, and the trash, withdraw and publish actions at the foot. The article editor
// owns the state and the requests; this box only lays them out.

export interface PublishPreview {
  id: string;
  theme?: {id: string; version: string};
  url: string;
  revision: number;
  expires_at: string;
}

export interface PublishBoxProps {
  article: Article | null;
  publicOrigin: string;
  canEdit: boolean;
  canPublish: boolean;
  canTrash?: boolean;
  /** A reusable section: it is approved, not published. */
  section: boolean;
  /** Edits not yet saved as a draft. */
  dirty: boolean;
  /** Any unsaved state, including the address and visibility inputs. */
  unsaved: boolean;
  locked: boolean;
  saveBlocked: boolean;
  publishBlocked: boolean;
  /** False while a new article has no content type to save into. */
  canCreate: boolean;
  previewBlocked: boolean;
  canPreview: boolean;
  previews: PublishPreview[];
  currentPreview: string | null;
  onRevokePreview: (id: string) => void;
  previewProblem?: ReactNode;
  previewOptions?: ReactNode;
  onPreview: () => void;
  path: string;
  setPath: (path: string) => void;
  /** The path the type's permalink template suggests (Settings › Permalinks). */
  suggestedPath?: string;
  visibility: string;
  setVisibility: (visibility: string) => void;
  /** Optional initial reader password set atomically when publishing privately for the first time. */
  initialPassword?: string;
  setInitialPassword?: (value: string) => void;
  onPublish: (event: FormEvent) => void;
  onChangeVisibility: () => void;
  onWithdraw: () => void;
  onTrash: () => void;
  onBrowseRevisions: () => void;
  /** The publication password of a private edition. */
  password?: ReactNode;
  /** The schedule disclosure. */
  schedule?: ReactNode;
  /** The approval of a reusable section. */
  approval?: ReactNode;
}

function liveURL(article: Article, origin: string) {
  if (article.visibility !== "public") return "";
  if (article.public_url && /^https?:\/\//i.test(article.public_url)) return article.public_url;
  if (!article.path?.startsWith("/") || article.path.startsWith("//")) return "";
  return new URL(article.path.split("/").map(encodeURIComponent).join("/"), origin).href;
}

export function PublishBox(props: PublishBoxProps) {
  const {article, section, locked, dirty} = props;
  const t = useMessages(articleMessages);
  const e = useMessages(editorMessages);
  const {locale: deskLocale} = useDeskLanguage();
  const live = article ? liveURL(article, props.publicOrigin) : "";
  const status = article?.visibility === "public" ? "Published" : article?.visibility === "private" ? "Private" : "Draft";
  const changed = !!article?.published_revision && String(article.published_revision) !== String(article.draft_revision);
  const publishing = props.canPublish && !section && (!!article || (props.canEdit && props.canCreate));
  const showInitialPassword = props.visibility === "private" && !article?.published_revision && props.setInitialPassword;
  return <>
    <div className="ps-publish-body">
      <div className="ps-actions ps-publish-draft-actions">
        {props.canEdit && <button form="article-draft-form" type="submit" className={article || props.canPublish ? undefined : "ps-primary"}
          disabled={props.saveBlocked || (article ? !dirty : !props.canCreate)}>{t(article ? "Save draft" : "Create draft")}</button>}
        {props.canPreview && (article || (props.canEdit && props.canCreate)) && <button type="button" disabled={props.previewBlocked} onClick={props.onPreview}>
          {t(article && !dirty ? "Create preview link" : "Save & preview")}</button>}
      </div>
      {article && props.canPreview && <>
        <details className="ps-publish-options"><summary>{t("Preview options")}</summary>{props.previewOptions}</details>
        {props.previewProblem && <p className="ps-notice" role="alert">{props.previewProblem}</p>}
        {props.previews.map(link => {
          const current = !dirty && props.currentPreview === link.id && String(link.revision) === String(article.draft_revision);
          const theme = link.theme ? `${link.theme.id}@${link.theme.version}` : t("Current theme");
          return <div key={link.id} className="ps-publish-preview">
            {current && <a href={link.url} target="_blank" rel="noreferrer">{t("Open preview ↗")}</a>}
            <span className="ps-muted">{t("Draft revision")} {String(link.revision)} · {!current && theme + " · "}{t("Expires {time}")
              .replace("{time}", new Date(link.expires_at).toLocaleTimeString(deskLocale))}</span>
            <button type="button" disabled={locked} onClick={() => props.onRevokePreview(link.id)}>{t("Revoke preview link")}</button>
          </div>;
        })}
        {props.currentPreview && !dirty && <UnpreparedPicturesNote key={props.currentPreview} contentID={article.content_id} revision={article.draft_revision}/>}
      </>}
      {!article && !publishing && <p className="ps-muted ps-publish-hint">{e("Save the draft to preview, schedule or publish it.")}</p>}
      {!!article?.hidden_rich_text_fields?.length && <div className="ps-notice" role="alert">
        <p>{t("Visitors will not see this text. It contains formatting that is not supported.")}</p>
        <p className="ps-muted">{article.hidden_rich_text_fields.map(field => field.label || field.field_key).join(", ")}</p>
      </div>}
      <div className="ps-publish-rows">
        <div className="ps-publish-row ps-publish-status">
          <span className="ps-publish-label">{t("Status")}</span>
          <strong>{t(status)}</strong>
          {changed && <span className="ps-publish-badge">{e("Unpublished changes")}</span>}
          {live && <a href={live} target="_blank" rel="noreferrer">{t("View live page ↗")}</a>}
        </div>
        {publishing && <form id="article-publication-form" className="ps-publish-form" onSubmit={props.onPublish}>
          <label className="ps-publish-row">
            <span className="ps-publish-label">{t("Visibility")}</span>
            <select id="article-publication-visibility" aria-label={t("Visibility")} value={props.visibility}
              aria-describedby={props.visibility === "private" ? "private-reader-access" : undefined}
              onChange={event => props.setVisibility(event.target.value)} disabled={locked}>
              <option value="public">{t("Public")}</option><option value="private">{t("Private")}</option>
            </select>
          </label>
          {showInitialPassword ? <label className="ps-publish-row">
            <span className="ps-publish-label">{e("Reader password (optional)")}</span>
            <input type="password" autoComplete="new-password" minLength={15} maxLength={1024} value={props.initialPassword ?? ""}
              placeholder={e("At least 15 characters")} disabled={locked}
              onChange={event => props.setInitialPassword?.(event.target.value)}/>
          </label> : <div id="private-reader-access" role="status" className="ps-muted">
            {props.visibility === "private" && !article?.published_revision && t("After publishing privately, set a publication password to give readers access.")}
          </div>}
          {changed && article?.path && props.visibility !== article.visibility &&
            <div className="ps-publish-row">
              <button type="button" disabled={props.publishBlocked} onClick={props.onChangeVisibility}>
                {e(props.visibility === "public" ? "Make revision {revision} public" : "Make revision {revision} private")
                  .replace("{revision}", String(article.published_revision))}
              </button>
              <bdi>{article.path}</bdi>
            </div>}
          <label className="ps-publish-row ps-publish-path">
            <span className="ps-publish-label">{t("Path")}</span>
            <input lang={article?.locale} value={props.path} onChange={event => props.setPath(event.target.value)} disabled={locked}
              placeholder={props.suggestedPath || (article ? `/${article.locale}/${article.slug || "article"}` : "/en/article")} required/>
          </label>
          <PathSuggestion suggested={props.suggestedPath ?? ""} path={props.path} currentPath={article?.path ?? ""}
            lastPath={article?.last_path ?? ""} lastPathTaken={!!article?.last_path_taken} disabled={locked} onUse={props.setPath}/>
          {dirty && !props.canEdit && <p className="ps-muted">{t("Save your changes before publishing the draft.")}</p>}
        </form>}
        {publishing && props.password}
        {publishing && props.schedule && <div className="ps-publish-row ps-publish-schedule">{props.schedule}</div>}
        {article && <div className="ps-publish-row ps-publish-revision-count">
          <span className="ps-publish-label">{e("Revisions")}</span>
          <strong>{String(article.draft_revision)}</strong>
          <button type="button" className="ps-link-button" onClick={props.onBrowseRevisions}>{e("Browse")}</button>
        </div>}
        {article && section && props.approval}
        {article && <details className="ps-publish-revisions"><summary>{t("Publication details")}</summary>
          <dl>
            <div><dt>{t("Draft revision")}</dt><dd>{String(article.draft_revision)}</dd></div>
            <div><dt>{t("Published revision")}</dt><dd>{article.published_revision ? String(article.published_revision) : t("None")}</dd></div>
          </dl>
        </details>}
      </div>
    </div>
    {((article && (props.canPublish || props.canTrash)) || publishing) && <div className="ps-publish-footer">
      <div className="ps-publish-removals">
        {article && (props.canTrash ?? props.canPublish) && <button type="button" className="ps-danger" disabled={locked || props.unsaved} onClick={props.onTrash}>{t("Move to Trash")}</button>}
        {article && props.canPublish && !section && !!article.published_revision && <button type="button" className="ps-danger" disabled={locked} onClick={props.onWithdraw}>{t("Withdraw")}</button>}
      </div>
      {publishing && <button form="article-publication-form" type="submit" className="ps-primary" disabled={!article ? (props.saveBlocked || !props.canCreate) : (dirty && props.canEdit ? props.saveBlocked : props.publishBlocked)}>
        {!article ? t("Publish") : dirty && props.canEdit ? `${t("Save draft")} → ${t("Publish")}` : changed ? e("Publish draft revision {revision}").replace("{revision}", String(article.draft_revision))
          : article.published_revision ? t("Update") : t("Publish")}
      </button>}
    </div>}
  </>;
}
