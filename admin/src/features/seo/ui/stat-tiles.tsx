// A row of number tiles, each optionally a link, as on a dashboard "At a glance" strip.
// Product-neutral (the app supplies every text and number format); an extraction candidate for
// @rcooler/react-admin.
import type {ReactNode} from "react";

export interface StatTile {
  key: string;
  value: ReactNode;
  label: ReactNode;
  /** Opens the list behind the number. */
  href?: string;
  /** Draws the number in the warning tone: something needs attention. */
  attention?: boolean;
}

export function StatTiles({label, items, className}: {label: string; items: readonly StatTile[]; className?: string}) {
  return <ul className={["ps-stat-tiles", className].filter(Boolean).join(" ")} aria-label={label}>
    {items.map(item => {
      const body = <><strong className="ps-stat-value">{item.value}</strong><span className="ps-stat-label">{item.label}</span></>;
      const tone = item.attention ? " ps-stat-attention" : "";
      return <li key={item.key} className={"ps-stat-tile" + tone}>
        {item.href ? <a href={item.href}>{body}</a> : <div>{body}</div>}
      </li>;
    })}
  </ul>;
}
