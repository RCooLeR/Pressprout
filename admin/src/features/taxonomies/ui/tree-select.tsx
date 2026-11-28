import type {SelectHTMLAttributes} from "react";

// A select whose options form a tree, indented with dashes as in the familiar admin parent
// pickers ("— Seeds", "— — Tomatoes"). Product-neutral: an extraction candidate for
// @rcooler/react-admin.

export interface TreeOption {
  value: string;
  label: string;
  depth: number;
}

export interface TreeSelectProps extends Omit<SelectHTMLAttributes<HTMLSelectElement>, "onChange" | "value" | "children"> {
  value: string;
  options: readonly TreeOption[];
  /** The empty choice at the top, such as "None"; left out when undefined. */
  noneLabel?: string;
  onChange: (value: string) => void;
}

export function TreeSelect({value, options, noneLabel, onChange, className, ...props}: TreeSelectProps) {
  return <select {...props} className={className ?? "rc-input"} value={value} onChange={event => onChange(event.target.value)}>
    {noneLabel !== undefined && <option value="">{noneLabel}</option>}
    {options.map(option => <option key={option.value} value={option.value}>{"— ".repeat(option.depth)}{option.label}</option>)}
  </select>;
}
