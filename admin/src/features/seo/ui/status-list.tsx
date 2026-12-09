// A checklist of settings or facts, each with a done/attention mark, a detail line and an action
// link ("Edit", "Open"). Product-neutral: the app supplies every text and the accessible state
// names; an extraction candidate for @rcooler/react-admin.
import type {ReactNode} from "react";

export interface StatusItem {
  key: string;
  title: ReactNode;
  detail?: ReactNode;
  /** "done" and "attention" draw a mark; undefined draws none (a plain row). */
  state?: "done" | "attention";
  /** A number or short value at the end of the row. */
  value?: ReactNode;
  action?: {label: string; href: string; external?: boolean};
}

export function StatusList({items, stateLabels}: {items: readonly StatusItem[]; stateLabels: {done: string; attention: string}}) {
  return <ul className="ps-status-list">
    {items.map(item => <li key={item.key}>
      {item.state && <span className={`ps-status-mark ps-status-${item.state}`} role="img" aria-label={stateLabels[item.state]}>
        {item.state === "done"
          ? <svg viewBox="0 0 24 24" width="12" height="12" aria-hidden="true"><path d="M5 12.5l4.5 4.5L19 7.5" fill="none" stroke="currentColor" strokeWidth="3" strokeLinecap="round" strokeLinejoin="round"/></svg>
          : <svg viewBox="0 0 24 24" width="12" height="12" aria-hidden="true"><path d="M12 7v6M12 17h.01" fill="none" stroke="currentColor" strokeWidth="3" strokeLinecap="round"/></svg>}
      </span>}
      <span className="ps-status-text">
        <span className="ps-status-title">{item.title}</span>
        {item.detail && <span className="ps-status-detail">{item.detail}</span>}
      </span>
      {item.value !== undefined && <span className="ps-status-value">{item.value}</span>}
      {item.action && <a className="ps-status-action" href={item.action.href}
        {...(item.action.external ? {target: "_blank", rel: "noopener noreferrer"} : {})}>{item.action.label}</a>}
    </li>)}
  </ul>;
}
