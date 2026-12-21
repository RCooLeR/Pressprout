import {useId} from "react";
import {blockMessages} from "../../block-messages";
import {useMessages} from "../../desk-language";
import {layouts, widthsOf} from "./mail-design";
import type {Block, Section} from "./mail-design";
import {mailMessages} from "./mail-messages";

type Change = (name: string, value: string) => void;

export function Color({label, value, change}: {label: string; value: string; change: (value: string) => void}) {
  return <label className="ps-mail-color"><input type="color" value={value} onChange={event => change(event.target.value)}/>{label}</label>;
}

const spacing = [0, 4, 8, 12, 16, 20, 24, 32, 40, 48, 56, 64];
function Size({label, value = "", sizes = spacing, change}: {label: string; value?: string; sizes?: number[]; change: (value: string) => void}) {
  return <label>{label}
    <select className="form-select" value={value} onChange={event => change(event.target.value)}>
      <option value="">—</option>
      {[...new Set([...sizes.map(item => item + "px"), value])].filter(Boolean).map(item => <option key={item}>{item}</option>)}
    </select>
  </label>;
}

export function Padding({value, change}: {value?: string; change: Change}) {
  const t = useMessages(mailMessages);
  return <Size label={t("Padding")} value={value} change={size => change("padding", size)}/>;
}

export function LayoutIcon({widths}: {widths: number[]}) {
  return <span className="ps-mail-layout-icon" aria-hidden="true">
    {widths.map((width, index) => <span key={index} style={{flex: width}}/>)}
  </span>;
}

export function SectionSettings({section, resize}: {section: Section; resize: (widths: number[]) => void}) {
  const t = useMessages(mailMessages);
  const widths = widthsOf(section).map(Math.round);
  widths[widths.length - 1] += 100 - widths.reduce((sum, value) => sum + value, 0);
  return <>
    <div className="ps-mail-layouts">
      {layouts.map(row => <button type="button" key={row.join()} aria-pressed={row.join() === widths.join()}
        aria-label={row.join(" / ")} title={row.join(" / ")} onClick={() => resize(row)}><LayoutIcon widths={row}/></button>)}
    </div>
    {widths.length > 1 && <div className="ps-mail-widths">
      <strong>{t("Width")}</strong><span dir="ltr">{widths.join("% / ")}%</span>
      {widths.slice(0, -1).map((width, index) => <label key={index}>
        {t("Column")} {index + 1}
        <input type="range" min={10} max={width + widths[index + 1] - 10} value={width}
          onChange={event => {
            const next = [...widths];
            next[index] = Number(event.target.value);
            next[index + 1] += width - next[index];
            resize(next);
          }}/>
      </label>)}
    </div>}
  </>;
}

export function BlockSettings({block, change, links}: {block: Block; change: Change; links: string[]}) {
  const t = useMessages(mailMessages);
  const fields = useMessages(blockMessages);
  const {tag, attrs} = block;
  const listID = useId();
  return <>
    {tag === "mj-button" && <>
      <label className="ps-mail-destination">{t("Button link")}
        <input className="form-control" dir="ltr" type="text" value={attrs.href ?? ""} placeholder="https://" list={listID}
          onChange={event => change("href", event.target.value)}/>
      </label>
      <datalist id={listID}>{links.map(link => <option key={link} value={link}/>)}</datalist>
      <Color label={t("Button color")} value={attrs["background-color"] ?? "#414141"} change={value => change("background-color", value)}/>
      <Size label={t("Corner radius")} value={attrs["border-radius"]} change={value => change("border-radius", value)}/>
    </>}
    {tag === "mj-image" && <>
      <label className="ps-mail-destination">{t("Image URL")}
        <input className="form-control" dir="ltr" value={attrs.src ?? ""} placeholder="https://" onChange={event => change("src", event.target.value)}/>
      </label>
      <label className="ps-mail-destination">{fields("Alt text")}
        <input className="form-control" dir="auto" value={attrs.alt ?? ""} onChange={event => change("alt", event.target.value)}/>
      </label>
      <span className="ps-mail-note">{t("Use a public HTTPS image. The desk shows its alt text without loading it.")}</span>
      <Size label={t("Width")} value={attrs.width} sizes={[32, 48, 64, 80, 100, 120, 160, 200, 240, 300, 400, 500, 600]}
        change={value => change("width", value)}/>
    </>}
    {tag === "mj-spacer" && <Size label={t("Height")} value={attrs.height} sizes={spacing.slice(1)} change={value => change("height", value)}/>}
    {tag === "mj-text" && <button type="button" className="rc-button" aria-pressed={attrs["font-weight"] === "bold"}
      onClick={() => change("font-weight", attrs["font-weight"] === "bold" ? "normal" : "bold")}><strong>{t("Bold")}</strong></button>}
    {(tag === "mj-text" || tag === "mj-button") && <>
      <Size label={t("Font size")} value={attrs["font-size"]} sizes={[12, 13, 14, 16, 18, 20, 22, 24, 26, 28, 32, 36, 40]}
        change={value => change("font-size", value)}/>
      <Color label={t("Text color")} value={attrs.color ?? (tag === "mj-text" ? "#000000" : "#ffffff")} change={value => change("color", value)}/>
    </>}
    {(tag === "mj-text" || tag === "mj-button" || tag === "mj-image") && <label>{t("Alignment")}
      <select className="form-select" value={attrs.align ?? (tag === "mj-text" ? "" : "center")} onChange={event => change("align", event.target.value)}>
        {tag === "mj-text" && <option value="">—</option>}
        <option value="left">{t("Left")}</option><option value="center">{t("Center")}</option><option value="right">{t("Right")}</option>
      </select>
    </label>}
    {tag === "mj-divider" && <>
      <Color label={t("Divider")} value={attrs["border-color"] ?? "#000000"} change={value => change("border-color", value)}/>
      <Size label={t("Width")} value={attrs["border-width"]} sizes={[1, 2, 3, 4, 5, 6, 8, 10]} change={value => change("border-width", value)}/>
    </>}
  </>;
}
