// The Design tab of a flexible module, a repeater row or a block. A theme's presets come first as
// cards; then the background (palette colour, gradient, and an image from the media library with its
// fit, anchor and overlay), text colours, sizes and weights from its type scale, padding and margin
// from its spacing scale in a box model, width and alignment as icon buttons, and an anchor. With a
// breakpoint, a Desktop/Phone switch edits the phone overrides (spacing, text sizes, text alignment);
// everything else applies to both. A value a preset or the desktop supplies shows as "↳" in the
// control that would override it. Copy and paste carry a design to another section.
import {useId, useMemo, useState, useSyncExternalStore} from "react";
import type {CSSProperties, ReactNode} from "react";
import {InputGroup, SegmentedControl} from "@rcooler/react-admin";
import {useMessages} from "../../../desk-language";
import {defineMessages} from "../../../desk-language-packs";
import {MediaField} from "../../../media-field";
import {useReferenceSummaries} from "../../../reference-picker";
import {backgroundPositions, cleanDesign, mergeDesign, overlayOpacities, targetPresets} from "./design-model";
import type {BackgroundImage, Design, DesignCatalog, DesignMedia, DesignPreset, DesignTarget, PaletteColor, Sides, TextStyle} from "./design-model";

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
  "Style", "No style", "From the style ({value})", "Gradient", "No gradient", "Background image",
  "Fit", "Fill", "Fill the section; the edges of the image may be cut off", "Fit whole", "Show the whole image",
  "Focus", "Top left", "Top right", "Left", "Right", "Bottom left", "Bottom right",
  "Overlay", "No overlay", "Overlay strength", "{value}%",
  "Copy design", "Paste design", "Design copied.", "Paste the copied design here", "Design of {name}",
]);

type Message = keyof typeof designMessages;
const stepNames: Record<string, Message> = {none: "None", s: "Small", m: "Medium", l: "Large", xl: "Extra large"};
const weightNames: Record<number, Message> = {100: "Thin", 200: "Extra light", 300: "Light", 400: "Regular", 500: "Medium (500)",
  600: "Semibold", 700: "Bold", 800: "Extra bold", 900: "Black"};
const positionNames: Record<string, Message> = {"top-left": "Top left", top: "Top", "top-right": "Top right", left: "Left", center: "Centre",
  right: "Right", "bottom-left": "Bottom left", bottom: "Bottom", "bottom-right": "Bottom right"};

const icon = (path: string) => <svg viewBox="0 0 24 24" width="16" height="16" fill="none" stroke="currentColor" strokeWidth="2"
  strokeLinecap="round" strokeLinejoin="round" aria-hidden="true"><path d={path}/></svg>;
const icons = {
  content: icon("M8 5v14M16 5v14"), wide: icon("M5 5v14M19 5v14"), full: icon("M2 5v14M22 5v14"),
  start: icon("M4 6h16M4 12h10M4 18h14"), center: icon("M4 6h16M7 12h10M5 18h14"), end: icon("M4 6h16M10 12h10M6 18h14"),
  top: icon("M5 4h14M12 8v12M8 12l4-4 4 4"), middle: icon("M5 12h14M12 3v5M12 16v5M9 6l3 2 3-2M9 18l3-2 3 2"),
  bottom: icon("M5 20h14M12 4v12M8 12l4 4 4-4"), stretch: icon("M5 4h14M5 20h14M12 7v10M9 9l3-3 3 3M9 15l3 3 3-3"),
  desktop: icon("M3 5h18v11H3zM8 20h8M12 16v4"), phone: icon("M8 3h8v18H8zM11 18h2"),
  cover: icon("M3 5h18v14H3zM3 5l18 14M21 5L3 19"), contain: icon("M3 5h18v14H3zM8 8h8v8H8z"),
  copy: icon("M9 9h11v11H9zM5 15H4V4h11v1"), paste: icon("M9 4h6v3H9zM7 5H5v16h14V5h-2M9 13h6M9 17h4"),
  check: icon("M5 12l5 5 9-10"),
};

/**
 * The last design copied in this browser, kept across editors and tabs: every open panel learns of a
 * copy, from this tab directly and from another tab through the storage event.
 */
const clipboardKey = "pressprout.design.clipboard";
const clipboardListeners = new Set<() => void>();
function subscribeClipboard(listener: () => void) {
  const storage = (event: StorageEvent) => { if (event.key === clipboardKey) listener(); };
  clipboardListeners.add(listener);
  window.addEventListener("storage", storage);
  return () => { clipboardListeners.delete(listener); window.removeEventListener("storage", storage); };
}
const clipboardText = () => { try { return localStorage.getItem(clipboardKey); } catch { return null; } };
function writeClipboard(design: Design) {
  try { localStorage.setItem(clipboardKey, JSON.stringify(design)); } catch { return; }
  for (const listener of clipboardListeners) listener();
}
function useClipboard(): Design | undefined {
  const text = useSyncExternalStore(subscribeClipboard, clipboardText);
  return useMemo(() => {
    try {
      const value = JSON.parse(text ?? "null");
      return value && typeof value === "object" && !Array.isArray(value) ? value as Design : undefined;
    } catch { return undefined; }
  }, [text]);
}

/** What a control shows when it holds no value: the inherited value, marked "↳", or the theme default. */
interface Fallback {mark: ReactNode; title: string;}

/**
 * A radio group of colour or gradient swatches. The first keeps the theme's colour, or shows the
 * inherited one; the chosen swatch has a check.
 */
function Swatches({label, choices, value, inherited, emptyLabel, disabled, onChange}: {
  label: string; choices: readonly PaletteColor[]; value: string | undefined; disabled: boolean;
  /** The colour a preset supplies when none is chosen, with its swatch and name. */
  inherited?: {fill: string; title: string};
  emptyLabel?: string;
  onChange: (next: string | undefined) => void;
}) {
  const t = useMessages(designMessages);
  const name = useId();
  const option = (key: string | undefined, title: string, fill?: string) => {
    const checked = (value ?? "") === (key ?? "");
    return <label className={`ps-swatch${key ? "" : " is-default"}${!key && inherited ? " is-inherited" : ""}${checked ? " is-checked" : ""}`} title={title} key={key ?? ""}>
      <input type="radio" className="visually-hidden" name={name} checked={checked} disabled={disabled} onChange={() => onChange(key)}/>
      <span className="ps-swatch-color" aria-hidden="true" style={fill ? {background: fill} : undefined}>{checked && key ? icons.check : !key && inherited ? "↳" : null}</span>
      <span className="visually-hidden">{title}</span>
    </label>;
  };
  return <div className="ps-swatches" role="radiogroup" aria-label={label}>
    {option(undefined, inherited?.title ?? emptyLabel ?? t("Theme default"), inherited?.fill)}
    {choices.map(choice => option(choice.key, choice.label || choice.key, choice.value))}
  </div>;
}

/** The "—" option of a segmented choice: the inherited value when there is one. */
function emptyOption(fallback: Fallback | undefined, defaultLabel: string) {
  return {value: "", label: fallback ? <span className="ps-inherited-mark">↳ {fallback.mark}</span> : "—", ariaLabel: fallback?.title ?? defaultLabel};
}

/** One text style: colour swatches, size steps and weights, as the theme offers them. */
function TextRow({name, catalog, style, inherited, phoneSize, phone, disabled, onStyle, onPhoneSize}: {
  name: string; catalog: DesignCatalog; style: TextStyle | undefined; phoneSize: string | undefined; phone: boolean; disabled: boolean;
  /** What applies without a value here: the preset's style on a desktop, the desktop's or the preset's on a phone. */
  inherited?: TextStyle;
  onStyle: (next: TextStyle) => void; onPhoneSize: (size: string | undefined) => void;
}) {
  const t = useMessages(designMessages);
  const sizes = catalog.font_sizes ?? [], weights = catalog.font_weights ?? [];
  const from = (value: string) => phone ? t("As on desktop ({value})", {value}) : t("From the style ({value})", {value});
  const color = !phone && inherited?.color ? catalog.palette?.find(entry => entry.key === inherited.color) : undefined;
  const size = inherited?.size ? {mark: inherited.size.toUpperCase(), title: from(inherited.size.toUpperCase())} : undefined;
  const weight = !phone && inherited?.weight ? {mark: String(inherited.weight), title: from(weightNames[inherited.weight] ? t(weightNames[inherited.weight]) : String(inherited.weight))} : undefined;
  return <div className="ps-design-text">
    <span className="ps-design-text-name">{name}</span>
    {!phone && !!catalog.palette?.length && <Swatches label={t("Colour of {name}", {name})} choices={catalog.palette} value={style?.color} disabled={disabled}
      inherited={color ? {fill: color.value, title: from(color.label || color.key)} : undefined} onChange={next => onStyle({...style, color: next})}/>}
    {sizes.length > 0 && <SegmentedControl size="small" label={t("Size of {name}", {name})} disabled={disabled}
      value={(phone ? phoneSize : style?.size) ?? ""} onChange={next => phone ? onPhoneSize(next || undefined) : onStyle({...style, size: next || undefined})}
      options={[emptyOption(size, t("Theme default")), ...sizes.map(step => ({value: step, label: step.toUpperCase(), ariaLabel: t("Size {step}", {step: step.toUpperCase()})}))]}/>}
    {!phone && weights.length > 0 && <SegmentedControl size="small" label={t("Weight of {name}", {name})} disabled={disabled}
      value={style?.weight ? String(style.weight) : ""} onChange={next => onStyle({...style, weight: next ? Number(next) : undefined})}
      options={[emptyOption(weight, t("Theme default")), ...weights.map(value => ({value: String(value),
        label: <span style={{fontWeight: value}}>Aa</span>, ariaLabel: weightNames[value] ? t(weightNames[value]) : String(value)}))]}/>}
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
    <select className={`ps-box-step is-${place}${!value && fallback ? " is-inherited" : ""}`} aria-label={t(label)} value={value ?? ""} disabled={disabled}
      onChange={event => change(event.target.value || undefined)}>
      {/* Short marks keep four pickers on a phone-wide panel; the names show as tooltips. */}
      <option value="" title={fallback ? (phone ? t("As on desktop ({value})", {value: mark(fallback)}) : t("From the style ({value})", {value: mark(fallback)})) : t("Theme default")}>
        {fallback ? "↳ " + mark(fallback) : "—"}</option>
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

/** The look of a preset on its card: its background, and "Aa" in its title or text colour and weight. */
function presetLook(preset: DesignPreset, catalog: DesignCatalog): {tile: CSSProperties; text: CSSProperties} {
  const color = (key?: string) => key ? catalog.palette?.find(entry => entry.key === key)?.value : undefined;
  const design = preset.design;
  const gradient = design.background?.gradient ? catalog.gradients?.find(entry => entry.key === design.background?.gradient)?.value : undefined;
  const title = Object.values(design.elements ?? {})[0];
  return {
    tile: {backgroundColor: color(design.background?.color), backgroundImage: gradient},
    text: {color: color(title?.color ?? design.text?.color), fontWeight: title?.weight ?? design.text?.weight},
  };
}

/** The theme's presets for this target as cards; the first card is no preset. */
function PresetCards({catalog, presets, value, disabled, onChange}: {
  catalog: DesignCatalog; presets: [string, DesignPreset][]; value: string | undefined; disabled: boolean; onChange: (next: string | undefined) => void;
}) {
  const t = useMessages(designMessages);
  const name = useId();
  const card = (key: string | undefined, label: string, preset?: DesignPreset) => {
    const look = preset ? presetLook(preset, catalog) : undefined;
    const checked = (value ?? "") === (key ?? "");
    return <label key={key ?? ""} className={`ps-preset${checked ? " is-checked" : ""}`} title={preset?.description}>
      <input type="radio" className="visually-hidden" name={name} checked={checked} disabled={disabled} onChange={() => onChange(key)}/>
      <span className={`ps-preset-tile${preset ? "" : " is-none"}`} aria-hidden="true" style={look?.tile}><span style={look?.text}>Aa</span></span>
      <span className="ps-preset-label">{label}</span>
    </label>;
  };
  return <div className="ps-presets" role="radiogroup" aria-label={t("Style")}>
    {card(undefined, t("No style"))}
    {presets.map(([key, preset]) => card(key, preset.label, preset))}
  </div>;
}

/** Nine anchor points for a background image, as a 3×3 grid of radio buttons. */
function PositionGrid({value, disabled, onChange}: {value: string | undefined; disabled: boolean; onChange: (next: string) => void}) {
  const t = useMessages(designMessages);
  const name = useId();
  const current = value ?? "center";
  return <div className="ps-position-grid" role="radiogroup" aria-label={t("Focus")}>
    {backgroundPositions.map(position => <label key={position} className={`ps-position${current === position ? " is-checked" : ""}`} title={t(positionNames[position])}>
      <input type="radio" className="visually-hidden" name={name} checked={current === position} disabled={disabled} onChange={() => onChange(position)}/>
      <span className="ps-position-dot" aria-hidden="true"/>
      <span className="visually-hidden">{t(positionNames[position])}</span>
    </label>)}
  </div>;
}

/** The background image: a media library tile, then how it fits, where it is anchored and its overlay. */
function BackgroundImageEditor({media, palette, value, disabled, onChange}: {
  media: DesignMedia; palette: readonly PaletteColor[]; value: BackgroundImage | undefined; disabled: boolean;
  onChange: (next: BackgroundImage | undefined) => void;
}) {
  const t = useMessages(designMessages);
  const strengthID = useId();
  const id = value?.version_id ?? "";
  const summaries = useReferenceSummaries("media", media.scope, [id]);
  const entry = summaries.lookup(id);
  const opacity = value?.opacity ?? 50;
  return <div className="ps-design-image">
    <MediaField label={t("Background image")} kind="image" value={id} required={false} disabled={disabled} locale={media.locale} session={media.session}
      summary={typeof entry === "object" ? entry : undefined} loading={!!id && entry === undefined} loadFailed={entry === "failed"}
      onChange={next => onChange(next ? {...value, version_id: next} : undefined)}/>
    {value && <>
      <div className="ps-design-choice"><span className="ps-design-label">{t("Fit")}</span>
        <SegmentedControl size="small" label={t("Fit")} value={value.size ?? "cover"} disabled={disabled}
          onChange={size => onChange({...value, size: size === "cover" ? undefined : size})}
          options={[{value: "cover", label: t("Fill"), icon: icons.cover, ariaLabel: t("Fill the section; the edges of the image may be cut off")},
            {value: "contain", label: t("Fit whole"), icon: icons.contain, ariaLabel: t("Show the whole image")}]}/></div>
      <div className="ps-design-choice"><span className="ps-design-label">{t("Focus")}</span>
        <PositionGrid value={value.position} disabled={disabled} onChange={position => onChange({...value, position: position === "center" ? undefined : position})}/></div>
      {palette.length > 0 && <div className="ps-design-choice"><span className="ps-design-label">{t("Overlay")}</span>
        <Swatches label={t("Overlay")} choices={palette} value={value.overlay} emptyLabel={t("No overlay")} disabled={disabled}
          onChange={overlay => onChange({...value, overlay, opacity: overlay ? value.opacity : undefined})}/></div>}
      {value.overlay && <div className="ps-design-choice"><label className="ps-design-label" htmlFor={strengthID}>{t("Overlay strength")}</label>
        <span className="ps-design-range"><input id={strengthID} type="range" min={overlayOpacities[0]} max={overlayOpacities.at(-1)} step={10} value={opacity}
          disabled={disabled} onChange={event => onChange({...value, opacity: Number(event.target.value)})}/>
          <output htmlFor={strengthID}>{t("{value}%", {value: String(opacity)})}</output></span></div>}
    </>}
  </div>;
}

/**
 * The design settings of one target. target says what the block, layout or repeater supports; value is
 * the stored design and onChange receives the next one (empty parts removed, undefined when empty).
 */
export function DesignPanel({catalog, target, value, disabled, url, media, onChange}: {
  catalog: DesignCatalog; target: DesignTarget; value: Design | undefined; disabled: boolean;
  /** The article's public address, to show where an anchor links. */
  url?: string;
  /** The media library, for a target that supports a background image. */
  media?: DesignMedia;
  onChange: (next: Design | undefined) => void;
}) {
  const t = useMessages(designMessages);
  const anchorID = useId();
  const [device, setDevice] = useState<"desktop" | "phone">("desktop");
  const [copied, setCopied] = useState(false);
  const clipboard = useClipboard();
  const phone = !!catalog.responsive && device === "phone";
  const supported = new Set(target.supports);
  const design = value ?? {};
  const mobile = design.mobile ?? {};
  const set = (next: Design) => onChange(cleanDesign(next) as Design | undefined);
  const setMobile = (next: Design["mobile"]) => set({...design, mobile: next});
  const palette = catalog.palette ?? [];
  const gradients = catalog.gradients ?? [];
  const presets = targetPresets(catalog, target);
  // What applies without the editor's own value: the preset on a desktop; on a phone, the preset's phone
  // value, else the desktop's.
  const preset = presets.find(([key]) => key === design.preset)?.[1].design;
  const desktop = mergeDesign(preset, {...design, mobile: undefined});
  const inherited: Design = phone ? mergeDesign(desktop, preset?.mobile as Design | undefined) : preset ?? {};
  const own: Design = phone ? mobile as Design : design;
  const colorOf = (key?: string) => key ? palette.find(entry => entry.key === key) : undefined;
  const fromStyle = (value: string) => t("From the style ({value})", {value});
  const inheritedColor = colorOf(inherited.background?.color);
  const inheritedGradient = inherited.background?.gradient ? gradients.find(entry => entry.key === inherited.background?.gradient) : undefined;
  const hasSpacing = (supported.has("padding") || supported.has("margin")) && (catalog.spacing?.length ?? 0) > 0;
  const hasLayout = supported.has("width") && !!catalog.widths?.length || supported.has("align");
  const hasBackground = supported.has("background") && (palette.length > 0 || gradients.length > 0) || supported.has("image") && !!media;
  const fallback = (value: string | undefined, label: (value: string) => string, mark: (value: string) => ReactNode): Fallback | undefined =>
    value ? {mark: mark(value), title: phone ? t("As on desktop ({value})", {value: label(value)}) : fromStyle(label(value))} : undefined;
  const iconOf = (value: string) => (icons as Record<string, ReactNode>)[value === "center" ? "center" : value] ?? value;
  const alignLabel = (value: string) => t(value === "start" ? "Start" : value === "center" ? "Centre" : value === "end" ? "End" : value === "stretch" ? "Stretch" : "Middle");
  const widthLabel = (value: string) => t(value === "content" ? "Content width" : value === "wide" ? "Wide" : "Full width");
  const copy = () => {
    const {anchor: _anchor, ...rest} = design;
    writeClipboard(rest);
    setCopied(true);
  };
  return <div className="ps-design">
    <div className="ps-design-tools">
      {catalog.responsive && <SegmentedControl size="small" label={t("Screen")} value={device} onChange={setDevice}
        options={[{value: "desktop", label: t("Desktop"), icon: icons.desktop}, {value: "phone", label: t("Phone"), icon: icons.phone}]}/>}
      <span className="ps-design-clipboard">
        <button type="button" className="ps-icon-text" disabled={!value} onClick={copy}>{icons.copy}{t("Copy design")}</button>
        {/* The anchor names one section, so a pasted design keeps this section's own. */}
        {clipboard && <button type="button" className="ps-icon-text" disabled={disabled} title={t("Paste the copied design here")}
          onClick={() => set({...clipboard, anchor: design.anchor})}>{icons.paste}{t("Paste design")}</button>}
        <span className="visually-hidden" role="status">{copied ? t("Design copied.") : ""}</span>
      </span>
    </div>
    {phone && <p className="ps-muted ps-design-hint">{t("On a phone you change spacing, text sizes and text alignment; the rest follows the desktop.")}</p>}
    {!phone && presets.length > 0 && <Section title={t("Style")}>
      <PresetCards catalog={catalog} presets={presets} value={preset ? design.preset : undefined} disabled={disabled}
        onChange={key => set({...design, preset: key})}/>
    </Section>}
    {!phone && hasBackground && <Section title={t("Background")}
      onReset={design.background ? () => set({...design, background: undefined}) : undefined}>
      {supported.has("background") && palette.length > 0 && <div className="ps-design-choice"><span className="ps-design-label">{t("Colour")}</span>
        <Swatches label={t("Colour")} choices={palette} value={design.background?.color} disabled={disabled}
          inherited={inheritedColor ? {fill: inheritedColor.value, title: fromStyle(inheritedColor.label || inheritedColor.key)} : undefined}
          onChange={color => set({...design, background: {...design.background, color}})}/></div>}
      {supported.has("background") && gradients.length > 0 && <div className="ps-design-choice"><span className="ps-design-label">{t("Gradient")}</span>
        <Swatches label={t("Gradient")} choices={gradients} value={design.background?.gradient} emptyLabel={t("No gradient")} disabled={disabled}
          inherited={inheritedGradient ? {fill: inheritedGradient.value, title: fromStyle(inheritedGradient.label || inheritedGradient.key)} : undefined}
          onChange={gradient => set({...design, background: {...design.background, gradient}})}/></div>}
      {supported.has("image") && media && <BackgroundImageEditor media={media} palette={palette} value={design.background?.image} disabled={disabled}
        onChange={image => set({...design, background: {...design.background, image}})}/>}
    </Section>}
    {(supported.has("text") || supported.has("elements") && !!target.elements?.length) && <Section title={t("Colours and text")}
      onReset={(phone ? mobile.text || mobile.elements : design.text || design.elements)
        ? () => phone ? setMobile({...mobile, text: undefined, elements: undefined}) : set({...design, text: undefined, elements: undefined}) : undefined}>
      {supported.has("text") && <TextRow name={t("Text")} catalog={catalog} style={design.text} phone={phone} disabled={disabled}
        inherited={phone ? {size: inherited.text?.size} : inherited.text}
        phoneSize={mobile.text?.size} onStyle={text => set({...design, text})} onPhoneSize={size => setMobile({...mobile, text: {size}})}/>}
      {supported.has("elements") && target.elements?.map(element => <TextRow key={element.key} name={element.label} catalog={catalog}
        style={design.elements?.[element.key]} phone={phone} disabled={disabled} phoneSize={mobile.elements?.[element.key]?.size}
        inherited={phone ? {size: inherited.elements?.[element.key]?.size} : inherited.elements?.[element.key]}
        onStyle={style => set({...design, elements: {...design.elements, [element.key]: style}})}
        onPhoneSize={size => setMobile({...mobile, elements: {...mobile.elements, [element.key]: {size}}})}/>)}
    </Section>}
    {hasSpacing && <Section title={t("Spacing")}
      onReset={(own.padding || own.margin)
        ? () => phone ? setMobile({...mobile, padding: undefined, margin: undefined}) : set({...design, padding: undefined, margin: undefined}) : undefined}>
      <BoxModel catalog={catalog} phone={phone} disabled={disabled} supportsPadding={supported.has("padding")} supportsMargin={supported.has("margin")}
        padding={own.padding} margin={own.margin} inherited={{padding: inherited.padding, margin: inherited.margin}}
        onPadding={padding => phone ? setMobile({...mobile, padding}) : set({...design, padding})}
        onMargin={margin => phone ? setMobile({...mobile, margin}) : set({...design, margin})}/>
    </Section>}
    {hasLayout && <Section title={t("Layout")} onReset={(phone ? mobile.align : design.width || design.align)
      ? () => phone ? setMobile({...mobile, align: undefined}) : set({...design, width: undefined, align: undefined}) : undefined}>
      {!phone && supported.has("width") && !!catalog.widths?.length && <div className="ps-design-choice"><span className="ps-design-label">{t("Width")}</span>
        <SegmentedControl size="small" label={t("Width")} value={design.width ?? ""} disabled={disabled}
          onChange={width => set({...design, width: width || undefined})}
          options={[emptyOption(fallback(inherited.width, widthLabel, iconOf), t("Theme default")), ...(catalog.widths ?? []).map(width => ({value: width,
            label: icons[width as "content" | "wide" | "full"], ariaLabel: widthLabel(width)}))]}/></div>}
      {supported.has("align") && <div className="ps-design-choice"><span className="ps-design-label">{t("Text alignment")}</span>
        <SegmentedControl size="small" label={t("Text alignment")} disabled={disabled}
          value={(phone ? mobile.align?.text : design.align?.text) ?? ""}
          onChange={text => phone ? setMobile({...mobile, align: {text: text || undefined}}) : set({...design, align: {...design.align, text: text || undefined}})}
          options={[emptyOption(fallback(inherited.align?.text, alignLabel, iconOf), t("Theme default")),
            {value: "start", label: icons.start, ariaLabel: t("Start")}, {value: "center", label: icons.center, ariaLabel: t("Centre")},
            {value: "end", label: icons.end, ariaLabel: t("End")}]}/></div>}
      {!phone && supported.has("align") && !!target.elements && <div className="ps-design-choice"><span className="ps-design-label">{t("Vertical alignment")}</span>
        <SegmentedControl size="small" label={t("Vertical alignment")} disabled={disabled} value={design.align?.vertical ?? ""}
          onChange={vertical => set({...design, align: {...design.align, vertical: vertical || undefined}})}
          options={[emptyOption(fallback(inherited.align?.vertical, alignLabel, value => iconOf(value === "start" ? "top" : value === "center" ? "middle" : value === "end" ? "bottom" : value)), t("Theme default")), {value: "start", label: icons.top, ariaLabel: t("Top")},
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
