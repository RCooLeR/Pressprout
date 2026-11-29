import {useMessages} from "../../desk-language";
import {permalinksMessages} from "./permalinks-messages";

// The Publish box's offer of the path the type's permalink template suggests. It never changes
// the path by itself: the author chooses it, and a published article moves only when published.
export function PathSuggestion({suggested, path, published, disabled, onUse}: {
  suggested: string; path: string; published: boolean; disabled?: boolean; onUse: (path: string) => void;
}) {
  const t = useMessages(permalinksMessages);
  if (!suggested || suggested === path) return null;
  return <div className="ps-path-suggestion">
    <span className="ps-muted">{t("Suggested path")}</span>{" "}
    <button type="button" className="ps-link-button" disabled={disabled} onClick={() => onUse(suggested)}>
      {t("Use {path}", {path: suggested})}
    </button>
    {published && path && <p className="ps-muted">{t("The current address will redirect (308) to the new path when you publish.")}</p>}
  </div>;
}
