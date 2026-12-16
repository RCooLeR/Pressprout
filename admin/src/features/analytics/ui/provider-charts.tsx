import {useState} from "react";
import {useDeskLanguage, useMessages} from "../../../desk-language";
import type {BreakdownItem, TimeSeriesPoint} from "../provider-api";
import {providerMessages} from "../provider-messages";

const donutPalette = [
  "#b88a3b", // warm ochre
  "#6e5194", // plum
  "#5a82a6", // slate blue
  "#b85f4b", // terracotta
  "#2e7d4f", // pressprout green
  "#4c9a8b", // teal
  "#8a7968", // warm stone
];

export function formatCompact(value: number, locale = "en"): string {
  if (!Number.isFinite(value)) return "0";
  if (Math.abs(value) >= 1000) {
    return new Intl.NumberFormat(locale, {notation: "compact", maximumFractionDigits: 1}).format(value);
  }
  return new Intl.NumberFormat(locale, {maximumFractionDigits: value % 1 === 0 ? 0 : 1}).format(value);
}

/** Minutes and seconds in the desk language, such as "1 min 35 s" or "1 хв 35 с". */
export function formatDuration(seconds: number, locale = "en"): string {
  const total = Number.isFinite(seconds) && seconds > 0 ? Math.round(seconds) : 0;
  const unit = (value: number, name: "minute" | "second") =>
    new Intl.NumberFormat(locale, {style: "unit", unit: name, unitDisplay: "narrow"}).format(value);
  const mins = Math.floor(total / 60);
  return mins > 0 ? `${unit(mins, "minute")} ${unit(total % 60, "second")}` : unit(total, "second");
}

/** A percentage given in percent units (12.5 for 12.5 %), rounded to one decimal in the desk language. */
export function formatPercent(value: number, locale = "en", signed = false): string {
  return new Intl.NumberFormat(locale, {style: "percent", maximumFractionDigits: 1, signDisplay: signed ? "exceptZero" : "auto"})
    .format((Number.isFinite(value) ? value : 0) / 100);
}

export function DeltaBadge({change, inverse = false}: {change?: number | null; inverse?: boolean}) {
  const {locale} = useDeskLanguage();
  if (change === undefined || change === null || !Number.isFinite(change)) return null;
  const rounded = Math.round(change * 10) / 10;
  const positive = inverse ? rounded <= 0 : rounded >= 0;
  const text = formatPercent(rounded, locale, true);
  return <span className={`ps-pd-delta ${positive ? "is-up" : "is-down"}`}>{text}</span>;
}

/** Dual-series comparison SVG line chart (current period solid vs previous period dashed), inspired by Site Kit. */
export function TrendLineChart({
  series,
  label,
  previousLabel,
  color = "var(--ps-green)",
  locale = "en",
  useSecondary = false,
}: {
  series: TimeSeriesPoint[];
  label: string;
  previousLabel?: string;
  color?: string;
  locale?: string;
  useSecondary?: boolean;
}) {
  const t = useMessages(providerMessages);
  const [hovered, setHovered] = useState<number | null>(null);
  if (!series.length) return <p className="ps-an-empty">{t("No time-series data in this period.")}</p>;
  const previous = previousLabel ?? t("Previous period");

  const curVals = series.map(p => (useSecondary ? (p.secondary ?? 0) : p.value));
  const prevVals = series.map(p => (useSecondary ? (p.previous_secondary ?? 0) : p.previous_value));
  const hasPrev = prevVals.some(v => v > 0);
  const maxVal = Math.max(1, ...curVals, ...(hasPrev ? prevVals : []));
  const w = 720;
  const h = 210;
  const padL = 46;
  const padR = 14;
  const padT = 14;
  const padB = 28;
  const innerW = w - padL - padR;
  const innerH = h - padT - padB;
  const xFor = (i: number) => (series.length === 1 ? padL + innerW / 2 : padL + (i / (series.length - 1)) * innerW);
  const yFor = (v: number) => padT + innerH - (v / maxVal) * innerH;

  const smoothPath = (vals: number[]) => {
    if (vals.length === 1) return `M${xFor(0)},${yFor(vals[0]!)}`;
    let d = `M${xFor(0)},${yFor(vals[0]!)}`;
    for (let i = 0; i < vals.length - 1; i++) {
      const x1 = xFor(i);
      const y1 = yFor(vals[i]!);
      const x2 = xFor(i + 1);
      const y2 = yFor(vals[i + 1]!);
      const cx = (x1 + x2) / 2;
      d += ` C${cx},${y1} ${cx},${y2} ${x2},${y2}`;
    }
    return d;
  };

  const curPath = smoothPath(curVals);
  const areaPath = `${curPath} L${xFor(series.length - 1)},${padT + innerH} L${xFor(0)},${padT + innerH} Z`;
  const prevPath = hasPrev ? smoothPath(prevVals) : "";

  const ticks = [0, 0.33, 0.66, 1].map(t => ({y: padT + innerH * (1 - t), val: maxVal * t}));
  const labelStep = Math.max(1, Math.floor(series.length / 6));
  const shortDay = (iso: string) => {
    const d = new Date(`${iso}T00:00:00Z`);
    if (Number.isNaN(d.getTime())) return iso;
    return new Intl.DateTimeFormat(locale, {month: "short", day: "numeric", timeZone: "UTC"}).format(d);
  };

  return <div className="ps-pd-trend">
    <div className="ps-pd-trend-legend">
      <span className="ps-pd-legend-item"><i className="is-solid" style={{background: color}}/> {label}</span>
      {hasPrev && <span className="ps-pd-legend-item"><i className="is-dashed"/> {previous}</span>}
      {hovered !== null && series[hovered] && <span className="ps-pd-legend-hover">
        <strong>{shortDay(series[hovered]!.date)}</strong>: {formatCompact(curVals[hovered]!, locale)}
        {hasPrev && <> ({previous}: {formatCompact(prevVals[hovered]!, locale)})</>}
      </span>}
    </div>
    <svg viewBox={`0 0 ${w} ${h}`} className="ps-pd-svg" role="img" aria-label={label} onMouseLeave={() => setHovered(null)}>
      {ticks.map((tick, idx) => <g key={idx}>
        <line x1={padL} y1={tick.y} x2={w - padR} y2={tick.y} className="ps-pd-grid"/>
        <text x={padL - 8} y={tick.y + 4} textAnchor="end" className="ps-pd-axis-text">{formatCompact(tick.val, locale)}</text>
      </g>)}
      <path d={areaPath} fill={color} opacity="0.09"/>
      {hasPrev && <path d={prevPath} fill="none" stroke="var(--ps-muted)" strokeWidth="1.6" strokeDasharray="3 3" opacity="0.7"/>}
      <path d={curPath} fill="none" stroke={color} strokeWidth="2.2" strokeLinecap="round"/>
      {series.map((pt, i) => {
        const x = xFor(i);
        const y = yFor(curVals[i]!);
        const showLabel = i === 0 || i === series.length - 1 || i % labelStep === 0;
        const bandW = innerW / Math.max(1, series.length);
        return <g key={pt.date}>
          {showLabel && <text x={x} y={h - 6} textAnchor="middle" className="ps-pd-axis-text">{shortDay(pt.date)}</text>}
          {hovered === i && <>
            <line x1={x} y1={padT} x2={x} y2={padT + innerH} className="ps-pd-crosshair"/>
            <circle cx={x} cy={y} r="4" fill={color} stroke="var(--ps-paper)" strokeWidth="2"/>
          </>}
          <rect x={x - bandW / 2} y={padT} width={Math.max(bandW, 8)} height={innerH} fill="transparent"
            onMouseEnter={() => setHovered(i)}/>
        </g>;
      })}
    </svg>
  </div>;
}

/** Interactive Site-Kit-style donut chart with tab switcher (Channels / Locations / Devices). */
export function DonutBreakdown({
  tabs,
  locale = "en",
}: {
  tabs: {key: string; label: string; items: BreakdownItem[]}[];
  locale?: string;
}) {
  const t = useMessages(providerMessages);
  const [activeKey, setActiveKey] = useState(tabs[0]?.key ?? "");
  const active = tabs.find(tab => tab.key === activeKey) ?? tabs[0];
  const items = (active?.items ?? []).slice(0, 5);
  const total = items.reduce((sum, item) => sum + item.value, 0);

  const r = 68;
  const cx = 90;
  const cy = 90;
  const circ = 2 * Math.PI * r;
  let offset = 0;

  return <div className="ps-pd-donut-wrap">
    {tabs.length > 1 && <div className="ps-pd-mini-tabs" role="tablist">
      {tabs.map(tab => <button key={tab.key} type="button" role="tab" aria-selected={tab.key === active?.key}
        className={tab.key === active?.key ? "is-active" : ""} onClick={() => setActiveKey(tab.key)}>
        {tab.label}
      </button>)}
    </div>}
    {!items.length || total <= 0
      ? <p className="ps-an-empty">{t("No breakdown data yet.")}</p>
      : <div className="ps-pd-donut-body">
        <svg viewBox="0 0 180 180" className="ps-pd-donut-svg" role="img" aria-label={active?.label}>
          <circle cx={cx} cy={cy} r={r} fill="none" stroke="var(--ps-soft)" strokeWidth="22"/>
          {items.map((item, idx) => {
            const frac = active?.key === "channels" ? item.share / 100 : item.value / total;
            const len = Math.max(0, frac * circ - 1.5);
            const dashOffset = -offset;
            offset += frac * circ;
            return <circle key={item.label} cx={cx} cy={cy} r={r} fill="none"
              stroke={donutPalette[idx % donutPalette.length]} strokeWidth="22"
              strokeDasharray={`${len} ${circ}`} strokeDashoffset={dashOffset}
              transform={`rotate(-90 ${cx} ${cy})`}/>;
          })}
          <text x={cx} y={cy - 4} textAnchor="middle" className="ps-pd-donut-center-sub">{t("By")}</text>
          <text x={cx} y={cy + 14} textAnchor="middle" className="ps-pd-donut-center-main">{active?.label}</text>
        </svg>
        <ul className="ps-pd-donut-legend">
          {items.map((item, idx) => <li key={item.label}>
            <span className="ps-pd-dot" style={{background: donutPalette[idx % donutPalette.length]}}/>
            <span className="ps-pd-donut-label">{item.label}</span>
            <strong className="ps-pd-donut-pct">{formatPercent(item.share, locale)}</strong>
            <span className="ps-pd-donut-val">{formatCompact(item.value, locale)}</span>
          </li>)}
        </ul>
      </div>}
  </div>;
}

/** Circular 0-100 Lighthouse/PageSpeed score gauge. */
export function ScoreGauge({label, score}: {label: string; score: number}) {
  const clamped = Math.max(0, Math.min(100, Math.round(score)));
  const r = 34;
  const circ = 2 * Math.PI * r;
  const tone = clamped >= 90 ? "is-good" : clamped >= 50 ? "is-warn" : "is-poor";
  return <div className={`ps-pd-gauge ${tone}`}>
    <svg viewBox="0 0 84 84" className="ps-pd-gauge-svg" role="img" aria-label={`${label}: ${clamped}`}>
      <circle cx="42" cy="42" r={r} fill="none" className="ps-pd-gauge-track" strokeWidth="7"/>
      <circle cx="42" cy="42" r={r} fill="none" className="ps-pd-gauge-arc" strokeWidth="7"
        strokeLinecap="round" strokeDasharray={`${(clamped / 100) * circ} ${circ}`}
        transform="rotate(-90 42 42)"/>
      <text x="42" y="47" textAnchor="middle" className="ps-pd-gauge-num">{clamped}</text>
    </svg>
    <span className="ps-pd-gauge-label">{label}</span>
  </div>;
}
