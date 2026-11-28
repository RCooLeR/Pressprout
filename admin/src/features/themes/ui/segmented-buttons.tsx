// A small group of mutually exclusive buttons (aria-pressed), such as Article/Archive or a
// preview width. Product-neutral; an extraction candidate for @rcooler/react-admin.
import type {ReactNode} from "react";

export interface SegmentedButtonsProps<Value extends string> {
  /** Accessible name of the group. */
  label: string;
  options: readonly {value: Value; label: ReactNode}[];
  value: Value;
  onChange: (value: Value) => void;
  disabled?: boolean;
  className?: string;
}

export function SegmentedButtons<Value extends string>({label, options, value, onChange, disabled, className}: SegmentedButtonsProps<Value>) {
  return <div role="group" aria-label={label} className={["ps-segmented", className].filter(Boolean).join(" ")}>
    {options.map(option => <button key={option.value} type="button" aria-pressed={option.value === value} disabled={disabled}
      onClick={() => onChange(option.value)}>{option.label}</button>)}
  </div>;
}
