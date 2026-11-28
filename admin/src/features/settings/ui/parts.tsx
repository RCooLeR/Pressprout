// Small product-neutral parts of the settings and tools screens: a file chooser that also takes a
// dropped file, a labelled progress bar, numbered steps, a grid of figures and a byte formatter.
// The app supplies every text. Extraction candidates for @rcooler/react-admin.
import {useId, useRef, useState} from "react";
import type {DragEvent, ReactNode} from "react";

export interface FileDropLabels {
  choose: string;
  replace: string;
  drop: string;
  /** The chosen file's line under its name, such as its size. */
  detail?: (file: File) => ReactNode;
}

export function FileDrop({label, description, accept, file, onFile, disabled, labels, className}: {
  label: ReactNode; description?: ReactNode; accept?: string; file?: File; onFile: (file: File) => void;
  disabled?: boolean; labels: FileDropLabels; className?: string;
}) {
  const id = useId();
  const input = useRef<HTMLInputElement>(null);
  const [over, setOver] = useState(false);
  const take = (files: FileList | null) => {
    const chosen = files?.[0];
    if (chosen && !disabled) onFile(chosen);
  };
  const drag = (event: DragEvent<HTMLDivElement>, entering: boolean) => {
    if (disabled || !event.dataTransfer.types.includes("Files")) return;
    event.preventDefault();
    setOver(entering);
  };
  return <div className={["ps-file-drop", over && "is-over", disabled && "is-disabled", className].filter(Boolean).join(" ")}
    onDragEnter={event => drag(event, true)} onDragOver={event => drag(event, true)} onDragLeave={event => drag(event, false)}
    onDrop={event => { drag(event, false); take(event.dataTransfer.files); }}>
    <label htmlFor={id} className="ps-file-drop-label">{label}</label>
    {description && <p className="ps-file-drop-description" id={`${id}-description`}>{description}</p>}
    <div className="ps-file-drop-zone">
      <svg width="22" height="22" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.8" strokeLinejoin="round" aria-hidden="true">
        <path d="M14 3H7a2 2 0 0 0-2 2v14a2 2 0 0 0 2 2h10a2 2 0 0 0 2-2V8zM14 3v5h5"/>
      </svg>
      <div className="ps-file-drop-file">
        {file ? <><b>{file.name}</b>{labels.detail && <span>{labels.detail(file)}</span>}</> : <span>{labels.drop}</span>}
      </div>
      <input ref={input} id={id} type="file" accept={accept} disabled={disabled} className="ps-file-drop-input"
        aria-describedby={description ? `${id}-description` : undefined}
        onChange={event => { take(event.currentTarget.files); event.currentTarget.value = ""; }}/>
      <button type="button" className="rc-button" disabled={disabled} onClick={() => input.current?.click()}>
        {file ? labels.replace : labels.choose}
      </button>
    </div>
  </div>;
}

/** A labelled native progress bar; without value it is indeterminate. */
export function ProgressBar({label, value, max = 1, detail}: {label: ReactNode; value?: number; max?: number; detail?: ReactNode}) {
  const id = useId();
  return <div className="ps-progress">
    <p className="ps-progress-label" id={id}>{label}</p>
    <progress aria-labelledby={id} value={value} max={max}/>
    {detail && <p className="ps-progress-detail">{detail}</p>}
  </div>;
}

export type StepState = "done" | "current" | "todo";

export function StepList({label, steps}: {label: string; steps: readonly {key: string; label: ReactNode; state: StepState}[]}) {
  return <ol className="ps-steps" aria-label={label}>
    {steps.map((step, index) => <li key={step.key} className={`is-${step.state}`} aria-current={step.state === "current" ? "step" : undefined}>
      <span className="ps-step-number" aria-hidden="true">{index + 1}</span>{step.label}
    </li>)}
  </ol>;
}

/** Figures with their labels, as a description list. */
export function StatGrid({items, label}: {items: readonly {key: string; value: ReactNode; label: ReactNode}[]; label?: string}) {
  return <dl className="ps-stat-grid" aria-label={label}>
    {items.map(item => <div key={item.key}><dt>{item.label}</dt><dd>{item.value}</dd></div>)}
  </dl>;
}

const byteUnits = ["byte", "kilobyte", "megabyte", "gigabyte", "terabyte"] as const;

/** 18.4 MB, 950 kB: decimal units in the reader's language. */
export function formatBytes(bytes: number, locale: string): string {
  let value = Math.max(0, bytes);
  let unit = 0;
  while (value >= 1000 && unit < byteUnits.length - 1) {
    value /= 1000;
    unit += 1;
  }
  return new Intl.NumberFormat(locale, {style: "unit", unit: byteUnits[unit], unitDisplay: "short",
    maximumFractionDigits: unit === 0 || value >= 100 ? 0 : 1}).format(value);
}

/** "3 hours ago" in the reader's language, from a time in the past or future. */
export function formatRelative(time: Date, now: Date, locale: string): string {
  const seconds = (time.getTime() - now.getTime()) / 1000;
  const format = new Intl.RelativeTimeFormat(locale, {numeric: "auto"});
  for (const [unit, size] of [["year", 31536000], ["month", 2592000], ["day", 86400], ["hour", 3600], ["minute", 60]] as const) {
    if (Math.abs(seconds) >= size) return format.format(Math.round(seconds / size), unit);
  }
  return format.format(Math.round(seconds), "second");
}
