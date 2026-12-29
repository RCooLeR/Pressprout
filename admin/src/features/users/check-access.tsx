import {useEffect, useState} from "react";
import {Notice} from "@rcooler/react-admin";
import {errorText} from "../../api";
import {useMessages} from "../../desk-language";
import {checkUserArticleAccess, searchCheckAccessArticles} from "./api";
import type {ArticleAccessCheck, CheckAccessArticleOption} from "./api";
import {StatusBadge} from "./ui/status-badge";
import {usersMessages} from "./users-messages";

export function CheckAccessPanel({userID, username, deny}: {
  userID: string;
  username: string;
  deny: (error: unknown) => boolean;
}) {
  const t = useMessages(usersMessages);
  const [search, setSearch] = useState("");
  const [articles, setArticles] = useState<CheckAccessArticleOption[]>([]);
  const [selectedID, setSelectedID] = useState("");
  const [checking, setChecking] = useState(false);
  const [result, setResult] = useState<ArticleAccessCheck>();
  const [problem, setProblem] = useState("");

  useEffect(() => {
    const request = new AbortController();
    searchCheckAccessArticles(search, request.signal).then(items => {
      if (!request.signal.aborted) {
        setArticles(items);
        setSelectedID(prev => items.some(item => item.content_id === prev) ? prev : (items[0]?.content_id ?? ""));
      }
    }).catch(() => {});
    return () => request.abort();
  }, [search]);

  const runCheck = async () => {
    const id = selectedID.trim();
    if (!id || checking) return;
    setChecking(true);
    setProblem("");
    try {
      const checked = await checkUserArticleAccess(userID, id);
      setResult(checked);
    } catch (error) {
      if (!deny(error)) setProblem(errorText(error));
    } finally {
      setChecking(false);
    }
  };

  const actionLabel = (action: string) => {
    switch (action) {
      case "read_draft": return t("Read drafts");
      case "preview": return t("Preview draft");
      case "edit": return t("Edit content");
      case "edit_shared_fields": return t("Edit shared fields");
      case "edit_seo": return t("Edit SEO");
      case "review": return t("Review drafts");
      case "publish": return t("Publish");
      case "trash": return t("Move to Trash");
      case "restore_trash": return t("Restore from Trash");
      default: return action;
    }
  };

  const reasonLabel = (reason?: string) => {
    switch (reason) {
      case "not_owner": return t("Only the article owner can access this draft.");
      case "missing_languages": return t("Requires content access in every language of this article.");
      case "published_requires_publish": return t("Trashing a published article requires publish access.");
      case "article_owner": return t("The article owner cannot review their own article.");
      case "allowed_by_other_grant": return t("Allowed by another grant.");
      case "no_grant": return t("No matching grant.");
      default: return "";
    }
  };

  return <section className="ps-users-section" aria-labelledby="ps-users-check-access-heading">
    <h2 id="ps-users-check-access-heading">{t("Check access")}</h2>
    <p className="ps-muted">{t("Pick an article to see what {username} can do and which grant allows it.", {username})}</p>
    <div style={{display: "flex", flexWrap: "wrap", gap: "0.5rem", alignItems: "center", marginBottom: "0.75rem"}}>
      <input type="search" className="form-control ps-users-short" value={search}
        placeholder={t("Filter articles…")} aria-label={t("Filter articles…")}
        onChange={event => setSearch(event.target.value)}/>
      <select className="form-select" style={{maxWidth: "24rem"}} value={selectedID}
        aria-label={t("Article")} onChange={event => setSelectedID(event.target.value)}>
        <option value="">{t("Choose an article")}</option>
        {articles.map(item => <option key={item.content_id} value={item.content_id}>
          {`${item.title || item.content_id} (${item.locale})`}
        </option>)}
      </select>
      <button type="button" className="rc-button" disabled={!selectedID || checking} onClick={() => void runCheck()}>
        {checking ? t("Checking…") : t("Check access")}
      </button>
    </div>
    {problem && <Notice tone="error" inline><p>{problem}</p></Notice>}
    {result && <div className="ps-panel" style={{padding: "0.75rem"}}>
      <p style={{marginTop: 0}}>
        <strong><bdi>{result.title || result.content_id}</bdi></strong> ({result.locale})
        {result.published ? ` · ${t("Published")}` : ""}
        {result.trashed ? ` · ${t("In Trash")}` : ""}
      </p>
      <table className="table table-sm" style={{marginBottom: 0}}>
        <thead>
          <tr>
            <th scope="col">{t("Action")}</th>
            <th scope="col">{t("Result")}</th>
            <th scope="col">{t("Reason / Grant")}</th>
          </tr>
        </thead>
        <tbody>
          {result.actions.map(act => <tr key={act.action}>
            <td>{actionLabel(act.action)}</td>
            <td><StatusBadge on={act.allowed}>{act.allowed ? t("Allowed") : t("Denied")}</StatusBadge></td>
            <td>
              {act.grant_ordinals?.length
                ? act.grant_ordinals.map(o => t("Grant {index}", {index: String(o + 1)})).join(", ")
                : reasonLabel(act.reason)}
            </td>
          </tr>)}
        </tbody>
      </table>
    </div>}
  </section>;
}
