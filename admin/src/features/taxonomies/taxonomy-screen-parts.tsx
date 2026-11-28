import type {ReactNode} from "react";
import {NavTabs, Notice} from "@rcooler/react-admin";
import type {NoticeTone} from "@rcooler/react-admin";
import type {DeskLocation} from "../../desk/router";
import {languageName} from "./taxonomies";

/** A notice for the address it was raised on; it stays behind when the reader moves on. */
export interface ScreenNotice {
  tone: NoticeTone;
  text: ReactNode;
  at: string;
}

export function ScreenNotices({notices, location, dismissLabel, onDismiss}: {
  notices: readonly ScreenNotice[];
  location: DeskLocation;
  dismissLabel: string;
  onDismiss: (notice: ScreenNotice) => void;
}) {
  return <>{notices.filter(notice => notice.at === location.href).map((notice, index) =>
    <Notice key={index} tone={notice.tone} dismissLabel={dismissLabel} onDismiss={() => onDismiss(notice)}><p>{notice.text}</p></Notice>)}</>;
}

/** One tab per language, each a link; nothing for a single-language site. */
export function LanguageTabs({label, locales, current, hrefFor, missing}: {
  label: string;
  locales: readonly string[];
  current: string;
  hrefFor: (locale: string) => string;
  /** Languages without a translation, shown with a plus. */
  missing?: ReadonlySet<string>;
}) {
  if (locales.length < 2) return null;
  return <NavTabs className="ps-term-language-tabs" label={label} items={locales.map(locale => ({
    key: locale,
    current: locale === current,
    href: hrefFor(locale),
    label: <>{missing?.has(locale) ? "+ " : ""}<span lang={locale}>{languageName(locale)}</span> <bdi className="ps-term-locale-code">{locale}</bdi></>,
  }))}/>;
}
