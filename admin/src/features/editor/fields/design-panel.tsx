// The Design tab of a flexible module or a block: background and text colours from the theme palette,
// text sizes and weights from its type scale, padding and margin from its spacing scale in a box model,
// width and alignment as icon buttons, and an anchor. With a breakpoint, a Desktop/Phone switch edits
// the phone overrides (spacing, text sizes, text alignment); everything else applies to both.
import {useId, useState} from "react";
import type {ReactNode} from "react";
import {InputGroup, SegmentedControl} from "@rcooler/react-admin";
import {useMessages} from "../../../desk-language";
import {defineMessages} from "../../../desk-language-packs";
import {cleanDesign} from "./design-model";
import type {Design, DesignCatalog, DesignTarget, PaletteColor, Sides, TextStyle} from "./design-model";

export const designMessages = defineMessages("features/editor/fields/design", [
  "Content", "Design", "Settings", "Background", "Colour", "Text", "Colours and text",
  "Colour of {name}", "Size of {name}", "Weight of {name}", "Theme default", "Size {step}",
  "Spacing", "Outer", "Inner", "Padding top", "Padding right", "Padding bottom", "Padding left", "Margin top", "Margin bottom",
  "None", "Small", "Medium", "Large", "Extra large", "As on desktop ({value})",
  "Desktop", "Phone", "Screen", "On a phone you change spacing, text sizes and text alignment; the rest follows the desktop.",
  "Layout", "Width", "Content width", "Wide", "Full width", "Text alignment", "Start", "Centre", "End",
  "Vertical alignment", "Top", "Middle", "Bottom", "Stretch",
  "Advanced", "Anchor", "Links can point here: {url}", "Start with a lowercase letter; use letters, digits and hyphens.", "Reset", "Reset {name}",
  "Thin", "Extra light", "Light", "Regular", "Medium (500)", "Semibold", "Bold", "Extra bold", "Black",
]);

type Message = keyof typeof designMessages;
const stepNames: Record<string, Message> = {none: "None", s: "Small", m: "Medium", l: "Large", xl: "Extra large"};
const weightNames: Record<number, Message> = {100: "Thin", 200: "Extra light", 300: "Light", 400: "Regular", 500: "Medium (500)",
  600: "Semibold", 700: "Bold", 800: "Extra bold", 900: "Black"};

const icon = (path: string) => <svg viewBox="0 0 24 24" width="16" height="16" fill="none" stroke="currentColor" strokeWidth="2"
  strokeLinecap="round" strokeLinejoin="round" aria-hidden="true"><path d={path}/></svg>;
const icons = {
  content: icon("M8 5v14M16 5v14"), wide: icon("M5 5v14M19 5v14"), full: icon("M2 5v14M22 5v14"),
  start: icon("M4 6h16M4 12h10M4 18h14"), center: icon("M4 6h16M7 12h10M5 18h14"), end: icon("M4 6h16M10 12h10M6 18h14"),
  top: icon("M5 4h14M12 8v12M8 12l4-4 4 4"), middle: icon("M5 12h14M12 3v5M12 16v5M9 6l3 2 3-2M9 18l3-2 3 2"),
  bottom: icon("M5 20h14M12 4v12M8 12l4 4 4-4"), stretch: icon("M5 4h14M5 20h14M12 7v10M9 9l3-3 3 3M9 15l3 3 3-3"),
  desktop: icon("M3 5h18v11H3zM8 20h8M12 16v4"), phone: icon("M8 3h8v18H8zM11 18h2"),
};

/** A radio group of colour swatches; the striped one keeps the theme's colour. */
function Swatches({label, palette, value, disabled, onChange}: {
  label: string; palette: readonly PaletteColor[]; value: string | undefined; disabled: boolean; onChange: (next: string | undefined) => void;
}) {
  const t = useMessages(designMessages);
  const name = useId();
  const option = (key: string | undefined, title: string, color?: string) => <label className={`ps-swatch${key ? "" : " is-default"}`} title={title} key={key ?? ""}>
    <input type="radio" className="visually-hidden" name={name} checked={(value ?? "") === (key ?? "")} disabled={disabled} onChange={() => onChange(key)}/>
    <span className="ps-swatch-color" aria-hidden="true" style={color ? {background: color} : undefined}/>
    <span className="visually-hidden">{title}</span>
  </label>;
  return <div className="ps-swatches" role="radiogroup" aria-label={label}>
    {option(undefined, t("Theme default"))}
    {palette.map(color => option(color.key, color.label || color.key, color.value))}
  </div>;
}

/** One text style: colour swatches, size steps and weights, as the theme offers them. */
function TextRow({name, catalog, style, phoneSize, phone, disabled, onStyle, onPhoneSize}: {
  name: string; catalog: DesignCatalog; style: TextStyle | undefined; phoneSize: string | undefined; phone: boolean; disabled: boolean;
  onStyle: (next: TextStyle) => void; onPhoneSize: (size: string | undefined) => void;
}) {
  const t = useMessages(designMessages);
  const sizes = catalog.font_sizes ?? [], weights = catalog.font_weights ?? [];
  const defaultSize = phone && style?.size ? t("As on desktop ({value})", {value: style.size.toUpperCase()}) : t("Theme default");
  return <div className="ps-design-text">
    <span className="ps-design-text-name">{name}</span>
    {!phone && !!catalog.palette?.length && <Swatches label={t("Colour of {name}", {name})} palette={catalog.palette} value={style?.color} disabled={disabled}
      onChange={color => onStyle({...style, color})}/>}
    {sizes.length > 0 && <SegmentedControl size="small" label={t("Size of {name}", {name})} disabled={disabled}
      value={(phone ? phoneSize : style?.size) ?? ""} onChange={size => phone ? onPhoneSize(size || undefined) : onStyle({...style, size: size || undefined})}
      options={[{value: "", label: "—", ariaLabel: defaultSize}, ...sizes.map(step => ({value: step, label: step.toUpperCase(), ariaLabel: t("Size {step}", {step: step.toUpperCase()})}))]}/>}
    {!phone && weights.length > 0 && <SegmentedControl size="small" label={t("Weight of {name}", {name})} disabled={disabled}
      value={style?.weight ? String(style.weight) : ""} onChange={weight => onStyle({...style, weight: weight ? Number(weight) : undefined})}
      options={[{value: "", label: "—", ariaLabel: t("Theme default")}, ...weights.map(weight => ({value: String(weight),
        label: <span style={{fontWeight: weight}}>Aa</span>, ariaLabel: weightNames[weight] ? t(weightNames[weight]) : String(weight)}))]}/>}
  </div>;
}

/** Padding inside and margin outside, one compact choice per side, drawn as a box model. */
function BoxModel({catalog, padding, margin, inherited, phone, supportsPadding, supportsMargin, disabled, onPadding, onMargin}: {
  catalog: DesignCatalog; padding?: Sides; margin?: Sides; inherited?: {padding?: Sides; margin?: Sides}; phone: boolean;
  supportsPadding: boolean; supportsMargin: boolean; disabled: boolean;
  onPadding: (next: Sides) => void; onMargin: (next: Sides) => void;
}) {
  const t = useMessages(designMessages);
  const steps = ["none", ...(catalog.spacing ?? [])];
  const mark = (step: string) => step === "none" ? "0" : step.toUpperCase();
  const side = (label: Message, value: string | undefined, fallback: string | undefined, place: string, change: (step: string | undefined) => void) =>
    <select className={`ps-box-step is-${place}`} aria-label={t(label)} value={value ?? ""} disabled={disabled}
      onChange={event => change(event.target.value || undefined)}>
      {/* Short marks keep four pickers on a phone-wide panel; the names show as tooltips. */}
      <option value="" title={phone && fallback ? t("As on desktop ({value})", {value: mark(fallback)}) : t("Theme default")}>
        {phone && fallback ? "↳ " + mark(fallback) : "—"}</option>
      {steps.map(step => <option key={step} value={step} title={t(stepNames[step] ?? "None")}>{mark(step)}</option>)}
    </select>;
  const inner = supportsPadding && <div className="ps-box-inner">
    <span className="ps-box-name">{t("Inner")}</span>
    {side("Padding top", padding?.top, inherited?.padding?.top, "top", top => onPadding({...padding, top}))}
    {side("Padding left", padding?.left, inherited?.padding?.left, "left", left => onPadding({...padding, left}))}
    <span className="ps-box-content" aria-hidden="true"/>
    {side("Padding right", padding?.right, inherited?.padding?.right, "right", right => onPadding({...padding, right}))}
    {side("Padding bottom", padding?.bottom, inherited?.padding?.bottom, "bottom", bottom => onPadding({...padding, bottom}))}
  </div>;
  if (!supportsMargin) return <div className="ps-box">{inner}</div>;
  return <div className="ps-box ps-box-outer">
    <span className="ps-box-name">{t("Outer")}</span>
    {side("Margin top", margin?.top, inherited?.margin?.top, "top", top => onMargin({...margin, top}))}
    {inner || <span className="ps-box-content" aria-hidden="true"/>}
    {side("Margin bottom", margin?.bottom, inherited?.margin?.bottom, "bottom", bottom => onMargin({...margin, bottom}))}
  </div>;
}

function Section({title, onReset, children}: {title: string; onReset?: () => void; children: ReactNode}) {
  const t = useMessages(designMessages);
  return <section className="ps-design-section" aria-label={title}>
    <div className="ps-design-head"><h4>{title}</h4>{onReset && <button type="button" className="ps-link" aria-label={t("Reset {name}", {name: title})} onClick={onReset}>{t("Reset")}</button>}</div>
    {children}
  </section>;
}

/**
 * The design settings of one target. target says what the block or layout supports; value is the
 * stored design and onChange receives the next one (empty parts removed, undefined when empty).
 */
export function DesignPanel({catalog, target, value, disabled, url, onChange}: {
  catalog: DesignCatalog; target: DesignTarget; value: Design | undefined; disabled: boolean;
  /** The article's public address, to show where an anchor links. */
  url?: string;
  onChange: (next: Design | undefined) => void;
}) {
  const t = useMessages(designMessages);
  const anchorID = useId();
  const [device, setDevice] = useState<"desktop" | "phone">("desktop");
  const phone = !!catalog.responsive && device === "phone";
  const supported = new Set(target.supports);
  const design = value ?? {};
  const mobile = design.mobile ?? {};
  const set = (next: Design) => onChange(cleanDesign(next) as Design | undefined);
  const setMobile = (next: Design["mobile"]) => set({...design, mobile: next});
  const palette = catalog.palette ?? [];
  const hasSpacing = (supported.has("padding") || supported.has("margin")) && (catalog.spacing?.length ?? 0) > 0;
  const hasLayout = supported.has("width") && !!catalog.widths?.length || supported.has("align");
  return <div className="ps-design">
    {catalog.responsive && <div className="ps-design-device">
      <SegmentedControl size="small" label={t("Screen")} value={device} onChange={setDevice}
        options={[{value: "desktop", label: t("Desktop"), icon: icons.desktop}, {value: "phone", label: t("Phone"), icon: icons.phone}]}/>
      {phone && <p className="ps-muted">{t("On a phone you change spacing, text sizes and text alignment; the rest follows the desktop.")}</p>}
    </div>}
    {!phone && supported.has("background") && palette.length > 0 && <Section title={t("Background")}
      onReset={design.background ? () => set({...design, background: undefined}) : undefined}>
      <Swatches label={t("Colour")} palette={palette} value={design.background?.color} disabled={disabled}
        onChange={color => set({...design, background: color ? {color} : undefined})}/>
    </Section>}
    {(supported.has("text") || supported.has("elements") && !!target.elements?.length) && <Section title={t("Colours and text")}
      onReset={(phone ? mobile.text || mobile.elements : design.text || design.elements)
        ? () => phone ? setMobile({...mobile, text: undefined, elements: undefined}) : set({...design, text: undefined, elements: undefined}) : undefined}>
      {supported.has("text") && <TextRow name={t("Text")} catalog={catalog} style={design.text} phone={phone} disabled={disabled}
        phoneSize={mobile.text?.size} onStyle={text => set({...design, text})} onPhoneSize={size => setMobile({...mobile, text: {size}})}/>}
      {supported.has("elements") && target.elements?.map(element => <TextRow key={element.key} name={element.label} catalog={catalog}
        style={design.elements?.[element.key]} phone={phone} disabled={disabled} phoneSize={mobile.elements?.[element.key]?.size}
        onStyle={style => set({...design, elements: {...design.elements, [element.key]: style}})}
        onPhoneSize={size => setMobile({...mobile, elements: {...mobile.elements, [element.key]: {size}}})}/>)}
    </Section>}
    {hasSpacing && <Section title={t("Spacing")}
      onReset={(phone ? mobile.padding || mobile.margin : design.padding || design.margin)
        ? () => phone ? setMobile({...mobile, padding: undefined, margin: undefined}) : set({...design, padding: undefined, margin: undefined}) : undefined}>
      <BoxModel catalog={catalog} phone={phone} disabled={disabled} supportsPadding={supported.has("padding")} supportsMargin={supported.has("margin")}
        padding={phone ? mobile.padding : design.padding} margin={phone ? mobile.margin : design.margin}
        inherited={phone ? {padding: design.padding, margin: design.margin} : undefined}
        onPadding={padding => phone ? setMobile({...mobile, padding}) : set({...design, padding})}
        onMargin={margin => phone ? setMobile({...mobile, margin}) : set({...design, margin})}/>
    </Section>}
    {hasLayout && <Section title={t("Layout")} onReset={(phone ? mobile.align : design.width || design.align)
      ? () => phone ? setMobile({...mobile, align: undefined}) : set({...design, width: undefined, align: undefined}) : undefined}>
      {!phone && supported.has("width") && !!catalog.widths?.length && <div className="ps-design-choice"><span className="ps-design-label">{t("Width")}</span>
        <SegmentedControl size="small" label={t("Width")} value={design.width ?? ""} disabled={disabled}
          onChange={width => set({...design, width: width || undefined})}
          options={[{value: "", label: "—", ariaLabel: t("Theme default")}, ...(catalog.widths ?? []).map(width => ({value: width,
            label: icons[width as "content" | "wide" | "full"], ariaLabel: t(width === "content" ? "Content width" : width === "wide" ? "Wide" : "Full width")}))]}/></div>}
      {supported.has("align") && <div className="ps-design-choice"><span className="ps-design-label">{t("Text alignment")}</span>
        <SegmentedControl size="small" label={t("Text alignment")} disabled={disabled}
          value={(phone ? mobile.align?.text : design.align?.text) ?? ""}
          onChange={text => phone ? setMobile({...mobile, align: {text: text || undefined}}) : set({...design, align: {...design.align, text: text || undefined}})}
          options={[{value: "", label: "—", ariaLabel: phone && design.align?.text ? t("As on desktop ({value})", {value: design.align.text}) : t("Theme default")},
            {value: "start", label: icons.start, ariaLabel: t("Start")}, {value: "center", label: icons.center, ariaLabel: t("Centre")},
            {value: "end", label: icons.end, ariaLabel: t("End")}]}/></div>}
      {!phone && supported.has("align") && !!target.elements && <div className="ps-design-choice"><span className="ps-design-label">{t("Vertical alignment")}</span>
        <SegmentedControl size="small" label={t("Vertical alignment")} disabled={disabled} value={design.align?.vertical ?? ""}
          onChange={vertical => set({...design, align: {...design.align, vertical: vertical || undefined}})}
          options={[{value: "", label: "—", ariaLabel: t("Theme default")}, {value: "start", label: icons.top, ariaLabel: t("Top")},
            {value: "center", label: icons.middle, ariaLabel: t("Middle")}, {value: "end", label: icons.bottom, ariaLabel: t("Bottom")},
            {value: "stretch", label: icons.stretch, ariaLabel: t("Stretch")}]}/></div>}
    </Section>}
    {!phone && supported.has("anchor") && <Section title={t("Advanced")}>
      <label className="ps-design-label" htmlFor={anchorID}>{t("Anchor")}</label>
      <InputGroup prepend="#"><input id={anchorID} value={design.anchor ?? ""} disabled={disabled} maxLength={64} pattern="[a-z][a-z0-9\-]{0,63}"
        title={t("Start with a lowercase letter; use letters, digits and hyphens.")} spellCheck={false} autoCapitalize="off"
        onChange={event => set({...design, anchor: event.target.value.trim().toLowerCase() || undefined})}/></InputGroup>
      {design.anchor && url && <p className="ps-muted ps-design-hint">{t("Links can point here: {url}", {url: `${url}#${design.anchor}`})}</p>}
    </Section>}
  </div>;
}
