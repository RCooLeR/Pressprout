// The installed releases grouped into themes for the Appearance grid: one entry per theme ID with
// its releases newest first, the active theme first. Pure functions, unit tested in
// test/themes-catalog.test.mjs.
import type {ThemeRelease, ThemeSelection} from "../../api";

export interface ThemeEntry {
  id: string;
  /** Every installed release of the theme, newest version first. */
  releases: ThemeRelease[];
  /** The release the card describes: the active one, else the newest. */
  current: ThemeRelease;
  /** Set when one of the theme's releases is the site's active release. */
  active?: ThemeRelease;
  /** Set when the selection's previous release belongs to this theme. */
  previous?: ThemeRelease;
  /** A release the site's visual design editor generated. */
  visual: boolean;
  /** A release Customize generated: the token values of an installed theme. */
  customized: boolean;
}

const visualPattern = /^pressprout-visual\.s[0-9a-f]{16}\.s[0-9a-f]{16}$/;

export function isVisualTheme(id: string) {
  return visualPattern.test(id);
}

const customizedPattern = /^pressprout-custom\.s[0-9a-f]{16}\.s[0-9a-f]{16}$/;

export function isCustomizedTheme(id: string) {
  return customizedPattern.test(id);
}

/** The generated design namespace of a site, as the server derives it from the site UUID. */
export function visualThemeID(siteID: string | undefined) {
  const hex = siteID?.replaceAll("-", "").toLowerCase();
  return hex && /^[0-9a-f]{32}$/.test(hex) ? `pressprout-visual.s${hex.slice(0, 16)}.s${hex.slice(16)}` : "";
}

export function sameRelease(left: ThemeRelease | null | undefined, right: ThemeRelease | null | undefined) {
  return !!left && !!right && left.id === right.id && left.version === right.version && left.digest === right.digest;
}

export function releaseKey({id, version, digest}: ThemeRelease) {
  return `${id}@${version}#${digest}`;
}

/** Orders stable major.minor.patch versions numerically; newer sorts first. */
export function compareVersions(left: string, right: string) {
  const parts = (version: string) => version.split(".").map(part => Number(part));
  const [a, b] = [parts(left), parts(right)];
  for (let index = 0; index < Math.max(a.length, b.length); index++) {
    const difference = (b[index] ?? 0) - (a[index] ?? 0);
    if (difference) return difference;
  }
  return 0;
}

export function groupThemes(releases: readonly ThemeRelease[], selection?: ThemeSelection): ThemeEntry[] {
  const byID = new Map<string, ThemeRelease[]>();
  for (const release of releases) byID.set(release.id, [...byID.get(release.id) ?? [], release]);
  // The active release may have been removed from disk; keep it visible so the site's state is clear.
  for (const release of [selection?.active, selection?.previous]) {
    if (release && !byID.get(release.id)?.some(known => sameRelease(known, release))) {
      byID.set(release.id, [...byID.get(release.id) ?? [], release]);
    }
  }
  const entries = [...byID].map(([id, group]): ThemeEntry => {
    const sorted = [...group].sort((left, right) => compareVersions(left.version, right.version));
    const active = sorted.find(release => sameRelease(release, selection?.active));
    const previous = sorted.find(release => sameRelease(release, selection?.previous));
    return {id, releases: sorted, current: active ?? sorted[0], active, previous, visual: isVisualTheme(id), customized: isCustomizedTheme(id)};
  });
  return entries.sort((left, right) => Number(!!right.active) - Number(!!left.active) || (left.id < right.id ? -1 : left.id > right.id ? 1 : 0));
}

/** Up to two letters for a theme without a screenshot: "pressprout.archive-demo" gives "AD". */
export function monogram(name: string) {
  const last = name.includes(" ") ? name : name.split(".").at(-1) ?? name;
  const words = last.split(/[\s._-]+/).filter(Boolean);
  const letters = (words.length > 1 ? words.slice(0, 2).map(word => word[0]) : [...(words[0] ?? "?")].slice(0, 1)).join("");
  return letters.toLocaleUpperCase();
}

/** Splits "id@version" as the details endpoint names template owners. */
export function splitPackage(owner: string): {id: string; version: string} {
  const at = owner.lastIndexOf("@");
  return at < 0 ? {id: owner, version: ""} : {id: owner.slice(0, at), version: owner.slice(at + 1)};
}

export function matchesSearch(query: string, ...texts: (string | undefined)[]) {
  const needle = query.trim().toLocaleLowerCase();
  return !needle || texts.some(text => text?.toLocaleLowerCase().includes(needle));
}
