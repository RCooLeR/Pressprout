import {useEffect, useState} from "react";

/**
 * Pages a list the screen already holds (a log of at most a few hundred rows) so it does not draw
 * thousands of pixels of table at once. Changing `resetKey` (a filter) goes back to page 1.
 */
export function usePagedRows<Row>(rows: readonly Row[], perPage = 50, resetKey = "") {
  const [page, setPage] = useState(1);
  useEffect(() => setPage(1), [resetKey]);
  const pageCount = Math.max(1, Math.ceil(rows.length / perPage));
  const current = Math.min(page, pageCount);
  return {
    rows: rows.slice((current - 1) * perPage, current * perPage),
    page: current,
    pageCount,
    total: rows.length,
    setPage,
  };
}
