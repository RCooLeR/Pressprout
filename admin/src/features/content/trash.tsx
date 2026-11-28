import {useEffect, useRef, useState} from "react";
import {ListTable, Notice, ScreenHeader, useListSelection} from "@rcooler/react-admin";
import type {ListColumn} from "@rcooler/react-admin";
import {api, APIError, errorText} from "../../api";
import type {Article, ArticleSummary} from "../../api";
import {useMessages} from "../../desk-language";
import {useAdminPatternLabels} from "../../desk/admin-pattern-labels";
import {trashMessages} from "./trash-messages";

const conflict = "The article changed. Review the refreshed Trash list before restoring it.";

// Trash: articles moved out of the library, restored one at a time or in bulk as unpublished
// drafts. The API pages Trash with a cursor, so the list keeps the cursor of every page it has
// seen and offers previous and next pages.
export function Trash({revision, onRestored, onOpen}: {
  revision: number; onRestored: () => void; onOpen: (id: string) => void;
}) {
  const t = useMessages(trashMessages);
  const labels = useAdminPatternLabels();
  const [items, setItems] = useState<ArticleSummary[]>([]);
  const [cursors, setCursors] = useState<string[]>([""]);
  const [page, setPage] = useState(1);
  const [next, setNext] = useState("");
  const [pending, setPending] = useState(true);
  const [readProblem, setReadProblem] = useState("");
  const [restoreProblem, setRestoreProblem] = useState("");
  const [restoring, setRestoring] = useState(false);
  const [restored, setRestored] = useState<string[]>([]);
  const [retry, setRetry] = useState(0);
  const read = useRef<AbortController | null>(null);
  const selection = useListSelection(items.map(item => item.content_id));
  const title = (item: ArticleSummary) => item.title || t("Untitled article");

  const load = async (target: number, known: string[]) => {
    read.current?.abort();
    const request = new AbortController();
    read.current = request;
    setPending(true);
    setReadProblem("");
    try {
      const after = known[target - 1] ?? "";
      const result = await api<{items: ArticleSummary[]; next?: string}>(
        `/content?state=trash${after ? `&after=${encodeURIComponent(after)}` : ""}`, "GET", undefined, undefined, request.signal);
      if (request.signal.aborted) return;
      setItems(result.items ?? []);
      setNext(result.next ?? "");
      setPage(target);
      if (result.next) setCursors(previous => [...previous.slice(0, target), result.next as string]);
    } catch (error) {
      if (!request.signal.aborted) setReadProblem(errorText(error));
    } finally {
      if (!request.signal.aborted) setPending(false);
    }
  };
  useEffect(() => {
    setCursors([""]);
    void load(1, [""]);
    return () => read.current?.abort();
  }, [revision, retry]);

  const restore = async (chosen: ArticleSummary[]) => {
    if (restoring || pending || !chosen.length) return;
    setRestoring(true);
    setRestoreProblem("");
    setRestored([]);
    const done: string[] = [];
    let problem = "";
    for (const item of chosen) {
      try {
        const draft = await api<Article>(`/content/${item.content_id}/trash`, "DELETE", undefined, item.version);
        done.push(draft.content_id);
      } catch (error) {
        problem = error instanceof APIError && [404, 409, 412].includes(error.status) ? conflict : errorText(error);
        break;
      }
    }
    setItems(previous => previous.filter(row => !done.includes(row.content_id)));
    setRestored(done);
    selection.clear();
    if (done.length) onRestored();
    if (problem) {
      setRestoreProblem(problem);
      if (problem === conflict) setRetry(previous => previous + 1);
    }
    setRestoring(false);
  };

  const columns: ListColumn<ArticleSummary>[] = [
    {key: "title", header: t("Title"), primary: true,
      render: item => <strong lang={item.title ? item.locale : undefined}>{title(item)}</strong>},
    {key: "locale", header: t("Language"), render: item => <bdi>{item.locale}</bdi>},
    {key: "revision", header: t("Draft revision"), render: item => String(item.draft_revision)},
  ];
  const busy = restoring || pending || !!readProblem;
  return <main className="ps-main ps-trash" id="main">
    <ScreenHeader title={t("Trash")}>
      {restoreProblem && <Notice tone="error">
        {restoreProblem === conflict ? t(conflict) : <>{t("Could not restore the article.")} <span lang="en">{restoreProblem}</span></>}
      </Notice>}
      {restored.length > 0 && <Notice tone="success" onDismiss={() => setRestored([])} dismissLabel={labels.dismiss}>
        <p>{restored.length === 1 ? t("Article restored as an unpublished draft.") :
          t("{count} articles restored as unpublished drafts.", {count: restored.length})}</p>
        {restored.length === 1 && <button type="button" className="rc-button" onClick={() => onOpen(restored[0])}>{t("Open restored draft")}</button>}
      </Notice>}
      {readProblem && <Notice tone="error">
        <p>{t("Could not load Trash.")} <span lang="en">{readProblem}</span></p>
        <button type="button" className="rc-button" onClick={() => setRetry(previous => previous + 1)}>{t("Retry")}</button>
      </Notice>}
    </ScreenHeader>
    <ListTable label={t("Trash")} rows={items} rowKey={item => item.content_id} rowLabel={title} columns={columns}
      rowActions={item => [{key: "restore", label: t("Restore as draft"), ariaLabel: t("Restore {title} as draft", {title: title(item)}),
        onSelect: () => void restore([item]), disabled: busy}]}
      selection={selection}
      bulkActions={{actions: [{value: "restore", label: t("Restore as drafts")}], label: labels.bulkActions, applyLabel: labels.apply,
        disabled: busy, onApply: () => void restore(items.filter(item => selection.selected.has(item.content_id)))}}
      pagination={{page, hasNext: !!next, disabled: pending || restoring, labels: labels.paginationLabels,
        onPage: target => void load(target, cursors)}}
      loading={pending} empty={t("Trash is empty.")} labels={{...labels.listTable, loading: t("Loading Trash…")}}/>
  </main>;
}
