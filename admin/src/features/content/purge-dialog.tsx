import {useMessages} from "../../desk-language";
import type {LibraryItem} from "./library/library-api";
import {articleTitle} from "./library/library-columns";
import {libraryMessages} from "./library/library-messages";
import {trashMessages} from "./trash-messages";
import {ConfirmDialog} from "./ui/confirm-dialog";

// The confirmation before deleting articles permanently from Trash. It names every article,
// with its language, because the deletion cannot be undone.
export function PurgeDialog({items, busy, onConfirm, onCancel}: {
  items: readonly LibraryItem[];
  busy: boolean;
  onConfirm: () => void;
  onCancel: () => void;
}) {
  const t = useMessages(trashMessages);
  const tl = useMessages(libraryMessages);
  return <ConfirmDialog className="ps-purge-dialog" tone="danger" busy={busy}
    title={items.length === 1 ? t("Delete this article permanently?") : t("Delete {count} articles permanently?", {count: items.length})}
    confirmLabel={t("Delete permanently")} busyLabel={t("Deleting…")} cancelLabel={t("Cancel")} onConfirm={onConfirm} onCancel={onCancel}>
    <p>{t("This cannot be undone. The articles below are deleted with all their revisions, comments, reviews, schedules and redirects. Menu items that link to them are removed and download packages pinned to them are revoked. Only a record that they existed is kept.")}</p>
    <ul className="ps-purge-list" aria-label={t("Articles to delete")}>
      {items.map(item => <li key={item.content_id}>
        <span className="ps-purge-title" lang={item.title ? item.locale : undefined}>{articleTitle(item, tl)}</span>
        {" "}<span className="ps-locale-chip">{item.locale}</span>
      </li>)}
    </ul>
  </ConfirmDialog>;
}
