import {useEffect, useId, useRef, useState} from "react";
import type {FormEvent, KeyboardEvent} from "react";
import type {ContentType} from "../../../api";
import {TaxonomySelector} from "../../../taxonomy";
import {ItemGardenProvider} from "../../../hooks/use-item-garden";
import {useMessages} from "../../../desk-language";
import {defaultPathTemplate} from "../../settings/permalinks";
import {skippedMessage} from "./library-actions";
import type {StatusOptions, StatusTarget} from "./library-actions";
import {hasUnpublishedChanges} from "./library-api";
import type {LibraryItem} from "./library-api";
import {articleTitle} from "./library-columns";
import {libraryMessages} from "./library-messages";

export function BulkEdit({action, onTag, items, types, busy, onRemove, onCancel, onApply}: {
  action: "edit" | "add-tag" | "remove-tag" | "add-category" | "remove-category";
  onTag: (tag: string) => void;
  items: readonly LibraryItem[];
  types: readonly ContentType[];
  busy: boolean;
  onRemove: (id: string) => void;
  onCancel: () => void;
  onApply: (target: StatusTarget, options?: StatusOptions) => void;
}) {
  const t = useMessages(libraryMessages);
  const legend = useId();
  const statusField = useRef<HTMLSelectElement>(null);
  const [target, setTarget] = useState<StatusTarget | "">("");
  const [publishUnpublished, setPublishUnpublished] = useState(false);

  const [tag, setTag] = useState("");
  const isCategory = action === "add-category" || action === "remove-category";
  const locale = items[0].locale;
  const sameLanguage = items.every(item => item.locale === locale);
  const garden = items.every(item => item.garden_id === items[0].garden_id) ? items[0].garden_id : undefined;
  const ready = action === "edit" ? !!target : sameLanguage && !!tag;
  const offerPublishUnpublished = (target === "published" || target === "private") && items.some(hasUnpublishedChanges);

  useEffect(() => { statusField.current?.focus(); }, []);

  // The address each chosen type suggests for an article's first publication.
  const templates = [...new Set(items.map(item => types.find(type => type.type_id === item.type_id)?.settings?.path_template || defaultPathTemplate))];

  const submit = (event: FormEvent) => {
    event.preventDefault();
    if (!ready || !items.length || busy) return;
    if (action !== "edit") onTag(tag);
    else if (target) onApply(target, {publishUnpublished: offerPublishUnpublished && publishUnpublished});
  };
  const keyDown = (event: KeyboardEvent) => {
    if (event.key === "Escape" && !busy) {
      event.preventDefault();
      onCancel();
    }
  };
  const headingKey = action === "edit" ? "Bulk edit"
    : action === "add-tag" ? "Add tag to drafts"
    : action === "remove-tag" ? "Remove tag from drafts"
    : action === "add-category" ? "Add category to drafts"
    : "Remove category from drafts";
  return <form className="ps-bulk-edit" aria-labelledby={legend} onSubmit={submit} onKeyDown={keyDown}>
    <fieldset disabled={busy}>
      <legend id={legend}>{t(headingKey)}</legend>
      <div className="ps-bulk-edit-grid">
        <ul className="ps-bulk-edit-items" aria-label={t("Selected articles")}>
          {items.map(item => <li key={item.content_id}>
            <button type="button" className="ps-bulk-edit-remove" onClick={() => onRemove(item.content_id)}
              aria-label={t("Remove “{title}” from the selection", {title: articleTitle(item, t)})}>
              <svg viewBox="0 0 24 24" width="14" height="14" fill="none" stroke="currentColor" strokeWidth="2.2" strokeLinecap="round" aria-hidden="true">
                <path d="M6 6l12 12M18 6L6 18"/>
              </svg>
            </button>
            <span lang={item.title ? item.locale : undefined}>{articleTitle(item, t)}</span>
            {target === "private" && item.scheduled_at && <small>{t(skippedMessage)}</small>}
            {(target === "published" || target === "private") && !item.published_revision && item.last_path && item.last_path_taken &&
              <small>{t("Its previous address {path} is now used by another page. Open Edit to choose a new path.", {path: item.last_path})}</small>}
          </li>)}
        </ul>
        <div className="ps-bulk-edit-fields">
          {action !== "edit" ? sameLanguage ?
            <ItemGardenProvider gardenID={garden}><TaxonomySelector kind={isCategory ? "category" : "tag"} locale={locale} value={tag} change={setTag} disabled={busy}/></ItemGardenProvider> :
            <p role="alert">{t(isCategory ? "Select articles in one language to edit categories." : "Select articles in one language to edit tags.")}</p> : <>
          <label className="ps-quick-field">{t("Status")}
            <select ref={statusField} className="rc-input" value={target} required onChange={event => setTarget(event.target.value as StatusTarget | "")}>
              <option value="">{t("Choose a status")}</option>
              <option value="published">{t("Published")}</option>
              <option value="private">{t("Private")}</option>
              <option value="draft">{t("Draft")}</option>
            </select>
          </label>
          {offerPublishUnpublished && <div className="ps-quick-check">
            <input id={`${legend}-publish-unpublished`} type="checkbox" checked={publishUnpublished}
              aria-describedby={`${legend}-publish-unpublished-help`}
              onChange={event => setPublishUnpublished(event.target.checked)}/>
            <span><label htmlFor={`${legend}-publish-unpublished`}>{t("Publish unpublished changes")}</label>
              <small id={`${legend}-publish-unpublished-help`} className="ps-muted">{t("Also publish the latest draft of selected live articles that have unpublished changes.")}</small></span>
          </div>}
          <p className="ps-muted">{t("Published and Private publish the latest draft of articles that are not live, at {path} the first time; live articles change only their visibility. Draft withdraws each publication and cancels pending schedules.",
            {path: templates.join(", ")})}</p></>}
          <div className="ps-quick-actions">
            <button type="submit" className="rc-button rc-button-primary" disabled={!ready || !items.length}>{t("Update")}</button>
            <button type="button" className="rc-button" onClick={onCancel}>{t("Cancel")}</button>
          </div>
        </div>
      </div>
    </fieldset>
  </form>;
}
