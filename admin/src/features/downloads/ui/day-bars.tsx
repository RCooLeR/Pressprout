// A bar per day with the values in a table for screen readers. The bars are decoration
// (aria-hidden); the table under them carries the same numbers. Product-neutral: an extraction
// candidate for @rcooler/react-admin (a dashboard sparkline).

export interface DayBar {key: string; label: string; value: number; text: string; detail?: string}

export function DayBars({bars, caption, dayHeader, valueHeader, detailHeader}: {
  bars: readonly DayBar[]; caption: string; dayHeader: string; valueHeader: string; detailHeader?: string;
}) {
  const highest = Math.max(1, ...bars.map(bar => bar.value));
  const ticks = bars.length > 1 ? [bars[0], bars[Math.floor((bars.length - 1) / 2)], bars[bars.length - 1]] : bars;
  return <figure className="ps-dl-bars">
    <div className="ps-dl-bars-plot" aria-hidden="true">
      {bars.map(bar => <span key={bar.key} className="ps-dl-bar" title={`${bar.label}: ${bar.text}`}
        style={{blockSize: `${Math.max(bar.value ? 3 : 0, Math.round(bar.value / highest * 100))}%`}}/>)}
    </div>
    <div className="ps-dl-bars-axis" aria-hidden="true">
      {ticks.map((bar, index) => <span key={`${bar.key}-${index}`}>{bar.label}</span>)}
    </div>
    {/* A hidden table still sizes to its content, so a hidden wrapper clips it. */}
    <div className="visually-hidden"><table>
      <caption>{caption}</caption>
      <thead><tr><th scope="col">{dayHeader}</th><th scope="col">{valueHeader}</th>{detailHeader && <th scope="col">{detailHeader}</th>}</tr></thead>
      <tbody>{bars.map(bar => <tr key={bar.key}><th scope="row">{bar.label}</th><td>{bar.text}</td>{detailHeader && <td>{bar.detail}</td>}</tr>)}</tbody>
    </table></div>
  </figure>;
}
