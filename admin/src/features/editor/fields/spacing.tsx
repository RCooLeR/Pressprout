// Space above and below a block or a flexible content module, chosen by the editor from the scale
// the active theme declares. The choices live in the article body's "spacing" map, keyed by the
// block's ID or the module row's ID; the public renderer turns them into classes.
import {useId, useRef, useState} from "react";
import {Popover} from "@rcooler/react-admin";
import {parseJSON, writeJSON} from "../../../api";
import {useMessages} from "../../../desk-language";
import {defineMessages} from "../../../desk-language-packs";

const messages = defineMessages("features/editor/fields/spacing", [
  "Spacing",
  "Space above",
  "Space below",
  "Theme default",
  "None",
  "Small",
  "Medium",
  "Large",
  "Extra large",
  "Spacing of {name}",
]);

/** Every step a theme can offer, smallest first. "none" is offered whenever a theme has a scale. */
export const spacingSteps = ["none", "s", "m", "l", "xl"] as const;
export type SpacingStep = typeof spacingSteps[number];
export interface Spacing {top?: SpacingStep; bottom?: SpacingStep;}

const stepNames = {none: "None", s: "Small", m: "Medium", l: "Large", xl: "Extra large"} as const;
const stepMarks = {none: "0", s: "S", m: "M", l: "L", xl: "XL"} as const;

/** Spacing for the rows of one editor, read from and written to the article body. */
export interface RowSpacing {
  /** The steps the active theme offers, "none" first; empty when it has no scale. */
  steps: readonly SpacingStep[];
  of: (id: string) => Spacing | undefined;
  change: (id: string, next: Spacing | undefined) => void;
  disabled: boolean;
}

/** The steps from a layout catalog's "spacing" list, in scale order. */
export function themeSpacingSteps(raw: unknown): SpacingStep[] {
  if (!Array.isArray(raw)) return [];
  const offered = spacingSteps.filter(step => step !== "none" && raw.includes(step));
  return offered.length ? ["none", ...offered] : [];
}

const isStep = (value: unknown): value is SpacingStep => typeof value === "string" && (spacingSteps as readonly string[]).includes(value);

function readDocument(body: string): Record<string, unknown> | undefined {
  try {
    const document = parseJSON(body);
    return document && typeof document === "object" && !Array.isArray(document) ? document as Record<string, unknown> : undefined;
  } catch { return undefined; }
}

/** The body's spacing choices by lowercase ID; malformed entries are left out. */
export function readSpacing(body: string): Record<string, Spacing> {
  const map = readDocument(body)?.spacing;
  if (!map || typeof map !== "object" || Array.isArray(map)) return {};
  const result: Record<string, Spacing> = {};
  for (const [id, entry] of Object.entries(map as Record<string, unknown>)) {
    if (!entry || typeof entry !== "object") continue;
    const {top, bottom} = entry as Record<string, unknown>;
    const spacing: Spacing = {...(isStep(top) ? {top} : {}), ...(isStep(bottom) ? {bottom} : {})};
    if (spacing.top || spacing.bottom) result[id.toLowerCase()] = spacing;
  }
  return result;
}

/** The body with one ID's spacing replaced; an empty choice removes the entry, and an empty map goes. */
export function writeSpacing(body: string, id: string, next: Spacing | undefined): string {
  const document = readDocument(body);
  if (!document) return body;
  const map = {...(document.spacing && typeof document.spacing === "object" && !Array.isArray(document.spacing) ? document.spacing as Record<string, unknown> : {})};
  const key = id.toLowerCase();
  if (next?.top || next?.bottom) map[key] = {...(next.top ? {top: next.top} : {}), ...(next.bottom ? {bottom: next.bottom} : {})};
  else delete map[key];
  const {spacing: _old, ...rest} = document;
  return writeJSON(Object.keys(map).length ? {...rest, spacing: map} : rest, true);
}

/** The body without spacing for blocks and rows that are gone. */
export function pruneSpacing(body: unknown, rowIDs: ReadonlySet<string>): unknown {
  if (!body || typeof body !== "object" || Array.isArray(body)) return body;
  const document = body as Record<string, unknown>;
  const map = document.spacing;
  if (!map || typeof map !== "object" || Array.isArray(map)) return body;
  const blocks = Array.isArray(document.blocks) ? document.blocks : [];
  const live = new Set([...rowIDs].map(id => id.toLowerCase()));
  for (const block of blocks) if (block && typeof block === "object" && typeof (block as {id?: unknown}).id === "string") live.add((block as {id: string}).id.toLowerCase());
  const kept = Object.fromEntries(Object.entries(map as Record<string, unknown>).filter(([id]) => live.has(id.toLowerCase())));
  if (Object.keys(kept).length === Object.keys(map).length) return body;
  const {spacing: _old, ...rest} = document;
  return Object.keys(kept).length ? {...rest, spacing: kept} : rest;
}

/** Two choices: space above and below, each the theme default or a step of the theme's scale. */
export function SpacingFields({steps, value, disabled, onChange}: {
  steps: readonly SpacingStep[]; value: Spacing | undefined; disabled: boolean; onChange: (next: Spacing | undefined) => void;
}) {
  const t = useMessages(messages);
  const id = useId();
  const choose = (side: "top" | "bottom", step: string) => {
    const next: Spacing = {...value, [side]: isStep(step) ? step : undefined};
    onChange(next.top || next.bottom ? next : undefined);
  };
  const select = (side: "top" | "bottom", label: string) => {
    const current = value?.[side];
    return <div className="ps-spacing-choice">
      <label htmlFor={`${id}-${side}`}>{label}</label>
      <select id={`${id}-${side}`} value={current ?? ""} disabled={disabled} onChange={event => choose(side, event.target.value)}>
        <option value="">{t("Theme default")}</option>
        {steps.map(step => <option key={step} value={step}>{t(stepNames[step])}</option>)}
        {current && !steps.includes(current) && <option value={current}>{t(stepNames[current])}</option>}
      </select>
    </div>;
  };
  return <div className="ps-spacing-fields">{select("top", t("Space above"))}{select("bottom", t("Space below"))}</div>;
}

/** A small button beside a module's title that opens its spacing choices and shows what is set. */
export function SpacingButton({spacing, id, name}: {spacing: RowSpacing; id: string; name: string}) {
  const t = useMessages(messages);
  const [open, setOpen] = useState(false);
  const anchor = useRef<HTMLButtonElement>(null);
  const value = spacing.of(id);
  const label = t("Spacing of {name}", {name});
  const mark = value ? `${value.top ? "↑" + stepMarks[value.top] : ""}${value.top && value.bottom ? " " : ""}${value.bottom ? "↓" + stepMarks[value.bottom] : ""}` : "";
  return <>
    <button type="button" ref={anchor} className={`ps-spacing-button${value ? " is-set" : ""}`} aria-label={label} title={label}
      aria-expanded={open} onClick={() => setOpen(!open)}>
      <svg viewBox="0 0 24 24" width="15" height="15" fill="none" stroke="currentColor" strokeWidth="1.9" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
        <path d="M4 4h16M4 20h16M12 8v8M9 10l3-3 3 3M9 14l3 3 3-3"/>
      </svg>
      {mark && <span aria-hidden="true">{mark}</span>}
    </button>
    <Popover open={open} anchorRef={anchor} placement="bottom-end" className="ps-spacing-popover" label={label} onClose={() => setOpen(false)}>
      <div><p className="ps-spacing-title">{t("Spacing")}</p>
        <SpacingFields steps={spacing.steps} value={value} disabled={spacing.disabled} onChange={next => spacing.change(id, next)}/>
      </div>
    </Popover>
  </>;
}

/** The spacing choices of the selected block, in the block settings. */
export function SpacingSection({spacing, id}: {spacing: RowSpacing; id: string}) {
  const t = useMessages(messages);
  return <section className="ps-inspector-spacing" aria-label={t("Spacing")}>
    <h4>{t("Spacing")}</h4>
    <SpacingFields steps={spacing.steps} value={spacing.of(id)} disabled={spacing.disabled} onChange={next => spacing.change(id, next)}/>
  </section>;
}
