import type {ReactNode} from "react";

// A small on/off status pill ("On", "Linked"). The text carries the meaning; the colour only
// repeats it. Extraction candidate for @rcooler/react-admin.
export function StatusBadge({on, children}: {on: boolean; children: ReactNode}) {
  return <span className={on ? "ps-status-badge is-on" : "ps-status-badge"}>{children}</span>;
}
