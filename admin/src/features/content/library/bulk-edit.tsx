import {useEffect, useId, useRef, useState} from "react";
import type {FormEvent, KeyboardEvent} from "react";
import {useMessages} from "../../../desk-language";
import type {StatusTarget} from "./library-actions";
import type {LibraryItem} from "./library-api";
import {articleTitle} from "./library-columns";
import {libraryMessages} from "./library-messages";

// Bulk edit: the selected articles, each removable from the selection, and the status to give
// them. It opens at the top of the table when "Edit status" is applied.

export function BulkEdit({items, busy, onRemove, onCancel, onApply}: {
  items: readonly LibraryItem[];
  busy: boolean;
  onRemove: (id: string) => void;
  onCancel: () => void;
  onApply: (target: StatusTarget) => void;
}) {
  const t = useMessages(libraryMessages);
  const legend = useId();
  const statusField = useRef<HTMLSelectElement>(null);
  const [target, setTarget] = useState<StatusTarget | "">("");

  useEffect(() => { statusField.current?.focus(); }, []);

  const submit = (event: FormEvent) => {
    event.preventDefault();
    if (target && items.length && !busy) onApply(target);
  };
  const keyDown = (event: KeyboardEvent) => {
    if (event.key === "Escape" && !busy) {
      event.preventDefault();
      onCancel();
    }
  };
  return <form className="ps-bulk-edit" aria-labelledby={legend} onSubmit={submit} onKeyDown={keyDown}>
    <fieldset disabled={busy}>
      <legend id={legend}>{t("Bulk edit")}</legend>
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
          </li>)}
        </ul>
        <div className="ps-bulk-edit-fields">
          <label className="ps-quick-field">{t("Status")}
            <select ref={statusField} className="rc-input" value={target} required onChange={event => setTarget(event.target.value as StatusTarget | "")}>
              <option value="">{t("Choose a status")}</option>
              <option value="published">{t("Published")}</option>
              <option value="private">{t("Private")}</option>
              <option value="draft">{t("Draft")}</option>
            </select>
          </label>
          <p className="ps-muted">{t("Published and Private publish the latest draft of articles that are not live, at /locale/slug the first time; live articles change only their visibility. Draft withdraws each publication and cancels pending schedules.")}</p>
          <div className="ps-quick-actions">
            <button type="submit" className="rc-button rc-button-primary" disabled={!target || !items.length}>{t("Update")}</button>
            <button type="button" className="rc-button" onClick={onCancel}>{t("Cancel")}</button>
          </div>
        </div>
      </div>
    </fieldset>
  </form>;
}
