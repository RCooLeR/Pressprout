import {useMessages} from "../../desk-language";
import {permalinksMessages} from "./permalinks-messages";

// The Publish box's offer of the path the type's permalink template suggests and any retained
// address from a prior publication. It never changes the path by itself: the author chooses it,
// and the redirect note appears only when the path actually differs from the live or previous one.
export function PathSuggestion({suggested, path, currentPath = "", lastPath = "", lastPathTaken = false, disabled, onUse}: {
  suggested: string; path: string; currentPath?: string; lastPath?: string; lastPathTaken?: boolean; disabled?: boolean; onUse: (path: string) => void;
}) {
  const t = useMessages(permalinksMessages);
  const trimmed = path.trim();
  const showTaken = !currentPath && !!lastPath && lastPathTaken;
  const showPrevious = !currentPath && !!lastPath && !lastPathTaken && lastPath !== trimmed;
  const showSuggested = !!suggested && suggested !== trimmed;
  const movingLive = !!currentPath && !!trimmed && trimmed !== currentPath;
  const movingPrevious = !currentPath && !!lastPath && !lastPathTaken && !!trimmed && trimmed !== lastPath;
  if (!showTaken && !showPrevious && !showSuggested && !movingLive && !movingPrevious) return null;
  return <div className="ps-path-suggestion">
    {showTaken && <p className="ps-notice" role="status">{t("Its previous address {path} is now used by another page. Choose a new path.", {path: lastPath})}</p>}
    {showPrevious && <p>
      <span className="ps-muted">{t("Previous path")}</span>{" "}
      <button type="button" className="ps-link-button" disabled={disabled} onClick={() => onUse(lastPath)}>
        {t("Use {path}", {path: lastPath})}
      </button>
    </p>}
    {showSuggested && <p>
      <span className="ps-muted">{t("Suggested path")}</span>{" "}
      <button type="button" className="ps-link-button" disabled={disabled} onClick={() => onUse(suggested)}>
        {t("Use {path}", {path: suggested})}
      </button>
    </p>}
    {movingLive && <p className="ps-muted">{t("The current address will redirect (308) to the new path when you publish.")}</p>}
    {movingPrevious && <p className="ps-muted">{t("The previous address will redirect (308) to the new path when you publish.")}</p>}
  </div>;
}
