import {useId} from "react";
import type {ReactNode} from "react";

// WordPress-style accordion: a column of sections with one open at a time. Each header is a
// button inside a heading; the open section's panel follows it. Product-neutral.

export interface AccordionSection {
  key: string;
  title: ReactNode;
  content: ReactNode;
}

export interface AccordionProps {
  label: string;
  sections: readonly AccordionSection[];
  /** The open section's key; "" closes every section. */
  open: string;
  onOpen: (key: string) => void;
  /** Heading level of the section titles. */
  level?: 2 | 3 | 4;
  disabled?: boolean;
  className?: string;
}

export function Accordion({label, sections, open, onOpen, level = 3, disabled, className}: AccordionProps) {
  const id = useId();
  const Heading = `h${level}` as const;
  return <div className={`rc-accordion${disabled ? " is-disabled" : ""}${className ? ` ${className}` : ""}`} role="group" aria-label={label}>
    {sections.map(section => {
      const expanded = section.key === open;
      const panel = `${id}-${section.key}`;
      return <section key={section.key} className={`rc-accordion-section${expanded ? " is-open" : ""}`}>
        <Heading className="rc-accordion-heading">
          <button type="button" className="rc-accordion-toggle" aria-expanded={expanded} aria-controls={panel} disabled={disabled}
            onClick={() => onOpen(expanded ? "" : section.key)}>
            <span>{section.title}</span>
            <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2.2" aria-hidden="true">
              <path d={expanded ? "M6 15l6-6 6 6" : "M6 9l6 6 6-6"}/>
            </svg>
          </button>
        </Heading>
        <div id={panel} className="rc-accordion-panel" hidden={!expanded}>{expanded && section.content}</div>
      </section>;
    })}
  </div>;
}
