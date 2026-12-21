import {useEffect, useState} from "react";
import type {FormEvent, ReactNode} from "react";
import {useMessages} from "../../desk-language";
import {deskHref, navigate} from "../../desk/router";
import {analyticsMessages} from "./analytics-messages";
import {addDays, customRange, presetRange, presets, rangeQuery, retainedDays, siteToday} from "./analytics-range";
import type {ChosenRange, Preset} from "./analytics-range";

// The reports' date range: a period (last 7, 30 or 90 days, last 12 months) or chosen days. Apply
// puts it in the address, so the browser's back button and a copied link keep it.
export function RangeBar({path, range, extra, children}: {
  path: string; range: ChosenRange; extra?: Readonly<Record<string, string>>; children?: ReactNode;
}) {
  const t = useMessages(analyticsMessages);
  const [preset, setPreset] = useState<Preset | "custom">(range.preset);
  const [from, setFrom] = useState(range.from);
  const [to, setTo] = useState(range.to);
  const [invalid, setInvalid] = useState(false);
  useEffect(() => {
    setPreset(range.preset);
    setFrom(range.from);
    setTo(range.to);
    setInvalid(false);
  }, [range.preset, range.from, range.to]);
  const today = siteToday();
  const oldest = addDays(today, 1 - retainedDays);
  const labels: Record<Preset, string> = {"7": t("Last 7 days"), "30": t("Last 30 days"), "90": t("Last 90 days"), "365": t("Last 12 months")};

  const choose = (value: string) => {
    if (value === "custom") {
      setPreset("custom");
      return;
    }
    const chosen = presetRange(value as Preset);
    setPreset(chosen.preset);
    setFrom(chosen.from);
    setTo(chosen.to);
    setInvalid(false);
  };
  const apply = (event: FormEvent) => {
    event.preventDefault();
    let next: ChosenRange;
    if (preset === "custom") {
      const chosen = customRange(from, to);
      if (!chosen) {
        setInvalid(true);
        return;
      }
      next = {...chosen, preset: "custom"};
    } else {
      next = presetRange(preset);
    }
    navigate(deskHref(path, {...extra, ...rangeQuery(next)}));
  };

  return <form className="ps-an-range" onSubmit={apply} aria-label={t("Date range")} noValidate>
    {children}
    <label>{t("Period")}
      <select className="form-select" value={preset} onChange={event => choose(event.target.value)}>
        {presets.map(value => <option key={value} value={value}>{labels[value]}</option>)}
        <option value="custom">{t("Custom dates")}</option>
      </select>
    </label>
    <label>{t("From")}
      <input className="form-control" type="date" value={from} min={oldest} max={today}
        onChange={event => { setFrom(event.target.value); setPreset("custom"); setInvalid(false); }}/>
    </label>
    <label>{t("To")}
      <input className="form-control" type="date" value={to} min={from || oldest} max={today}
        onChange={event => { setTo(event.target.value); setPreset("custom"); setInvalid(false); }}/>
    </label>
    <button type="submit" className="rc-button">{t("Apply")}</button>
    <p className="ps-an-range-note">{t("Whole days in the site time zone; up to two years are kept.")}</p>
    {invalid && <p className="ps-an-error" role="alert">{t("Choose both dates in order, within the last two years.")}</p>}
  </form>;
}
