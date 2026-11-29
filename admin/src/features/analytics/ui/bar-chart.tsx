import {useId, useState} from "react";

// Daily bars, stacked when there are several series, with the same numbers in a table. The plot
// is decoration (aria-hidden); the table is always in the page for screen readers and becomes
// visible with the "Show as table" toggle. Product-neutral: an extraction candidate for
// @rcooler/react-admin, together with the Downloads DayBars it generalises.

export interface ChartSeries {label: string; tone: "primary" | "secondary" | "tertiary" | "quaternary"}
export interface ChartDay {key: string; label: string; values: readonly number[]}

export interface BarChartLabels {
  caption: string;
  day: string;
  total: string;
  showTable: string;
  hideTable: string;
}

const ticksFor = (days: readonly ChartDay[]) => {
  if (days.length <= 1) return days;
  const marks = Math.min(5, days.length);
  return Array.from({length: marks}, (_, index) => days[Math.round(index * (days.length - 1) / (marks - 1))]);
};

export function BarChart({days, series, labels, format}: {
  days: readonly ChartDay[]; series: readonly ChartSeries[]; labels: BarChartLabels; format: (value: number) => string;
}) {
  const [table, setTable] = useState(false);
  const id = useId();
  const totals = days.map(day => day.values.reduce((sum, value) => sum + value, 0));
  const highest = Math.max(1, ...totals);
  const stacked = series.length > 1;
  return <figure className="ps-an-chart">
    <div className="ps-an-chart-tools">
      {stacked && <ul className="ps-an-legend" aria-hidden="true">
        {series.map(entry => <li key={entry.label}><span className={`ps-an-swatch is-${entry.tone}`}/>{entry.label}</li>)}
      </ul>}
      <button type="button" className="rc-button ps-an-table-toggle" aria-expanded={table} aria-controls={id} onClick={() => setTable(shown => !shown)}>
        {table ? labels.hideTable : labels.showTable}
      </button>
    </div>
    <div className="ps-an-plot" aria-hidden="true">
      {days.map((day, index) => <span key={day.key} className="ps-an-column" title={`${day.label}: ${format(totals[index])}`}>
        {day.values.map((value, part) => value > 0 && <span key={part} className={`ps-an-bar is-${series[part]?.tone ?? "primary"}`}
          style={{blockSize: `${Math.max(2, value / highest * 100)}%`}}/>)}
      </span>)}
    </div>
    <div className="ps-an-axis" aria-hidden="true">
      {ticksFor(days).map((day, index) => <span key={`${day.key}-${index}`}>{day.label}</span>)}
    </div>
    {/* A hidden table still sizes to its content, so a hidden wrapper clips it. */}
    <div id={id} className={table ? "ps-an-chart-table" : "visually-hidden"}>
      <table className="rc-list-table">
        <caption>{labels.caption}</caption>
        <thead><tr>
          <th scope="col">{labels.day}</th>
          {stacked && series.map(entry => <th key={entry.label} scope="col" className="ps-an-number">{entry.label}</th>)}
          <th scope="col" className="ps-an-number">{labels.total}</th>
        </tr></thead>
        <tbody>{days.map((day, index) => <tr key={day.key}>
          <th scope="row">{day.label}</th>
          {stacked && day.values.map((value, part) => <td key={part} className="ps-an-number">{format(value)}</td>)}
          <td className="ps-an-number">{format(totals[index])}</td>
        </tr>)}</tbody>
      </table>
    </div>
  </figure>;
}
