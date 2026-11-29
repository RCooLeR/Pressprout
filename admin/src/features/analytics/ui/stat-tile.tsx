import type {ReactNode} from "react";

// A figure with its label and an optional line under it, such as the change against the previous
// period. Product-neutral: an extraction candidate for @rcooler/react-admin (dashboard tiles).

export function StatTile({label, value, detail}: {label: string; value: string; detail?: ReactNode}) {
  return <section className="ps-an-tile">
    <h2 className="ps-an-tile-label">{label}</h2>
    <p className="ps-an-tile-value">{value}</p>
    {detail && <p className="ps-an-tile-detail">{detail}</p>}
  </section>;
}

/** The change from previous to current as a signed whole percentage, or undefined without a base. */
export function percentChange(current: number, previous: number): number | undefined {
  if (previous <= 0) return undefined;
  return Math.round((current - previous) / previous * 100);
}
