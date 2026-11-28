// A failed request inside a box or a row: what failed, the server's detail and a retry button.
// Product-neutral: an extraction candidate for @rcooler/react-admin.

export function LoadProblem({message, detail, retryLabel, onRetry, compact}: {
  message: string; detail?: string; retryLabel: string; onRetry: () => void;
  /** One line for a table cell instead of a block. */
  compact?: boolean;
}) {
  return <div className={compact ? "ps-load-problem is-compact" : "ps-load-problem"}>
    <p role="alert">{message}{detail && <> <span className="ps-load-problem-detail" lang="en">{detail}</span></>}</p>
    <button type="button" className="rc-button" onClick={onRetry}>{retryLabel}</button>
  </div>;
}
