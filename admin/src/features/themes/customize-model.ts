// Customize: the token values of an installed theme. Pure functions that mirror the server's token
// rules (internal/themes/tokens.go), unit tested in test/themes-customize.test.mjs.
import type {ThemeToken, ThemeTokenType} from "./themes-api";

export type TokenValues = Record<string, string>;

/** Field groups in the order the form shows them. */
export const tokenGroups = [
  {type: "color", label: "Colours"},
  {type: "length", label: "Sizes"},
  {type: "font", label: "Fonts"},
  {type: "choice", label: "Options"},
] as const satisfies readonly {type: ThemeTokenType; label: string}[];

const colorPattern = /^#[0-9a-f]{6}$/;
const lengthPattern = /^(0|([0-9]{1,4}(\.[0-9]{1,3})?|\.[0-9]{1,3})(px|rem|em|ch|ex|vw|vh|%))$/;
const unquotedFamily = /^[A-Za-z][A-Za-z0-9-]*( [A-Za-z][A-Za-z0-9-]*)*$/;
const quotedName = /^[\p{L}\p{N}-]+( [\p{L}\p{N}-]+)*$/u;
const genericFamilies = new Set(["serif", "sans-serif", "monospace", "cursive", "fantasy", "system-ui", "ui-serif",
  "ui-sans-serif", "ui-monospace", "ui-rounded", "math", "emoji"]);

/** Font stacks offered as suggestions; any valid stack can be typed. */
export const fontSuggestions = [
  "system-ui, sans-serif", "Georgia, serif", "\"Iowan Old Style\", Georgia, serif", "Inter, system-ui, sans-serif",
  "\"Segoe UI\", Roboto, sans-serif", "ui-monospace, monospace",
];

/** The canonical form the server stores: lowercase colours, ", " between font families. */
export function normalizeTokenValue(token: Pick<ThemeToken, "type">, value: string) {
  const trimmed = value.trim();
  if (token.type === "color") return trimmed.toLowerCase();
  if (token.type === "font") return trimmed.split(",").map(part => part.trim().split(/\s+/).join(" ")).join(", ");
  return trimmed;
}

function validFontStack(value: string) {
  if (!value) return false;
  return value.split(", ").every(family => genericFamilies.has(family) || unquotedFamily.test(family) ||
    (family.length >= 3 && family.startsWith("\"") && family.endsWith("\"") && quotedName.test(family.slice(1, -1))));
}

/** Whether a normalized value is valid for the token's type. */
export function validTokenValue(token: Pick<ThemeToken, "type" | "options">, value: string) {
  if (value.length > 200) return false;
  switch (token.type) {
  case "color": return colorPattern.test(value);
  case "length": return lengthPattern.test(value);
  case "font": return validFontStack(value);
  case "choice": return !!token.options?.includes(value);
  }
}

export function tokenValues(tokens: readonly ThemeToken[]): TokenValues {
  return Object.fromEntries(tokens.map(token => [token.key, token.value]));
}

/** The normalized values that differ from the base theme's: what a customization stores. */
export function changedValues(base: readonly ThemeToken[], values: TokenValues): TokenValues {
  const changed: TokenValues = {};
  for (const token of base) {
    const value = normalizeTokenValue(token, values[token.key] ?? token.value);
    if (value !== token.value) changed[token.key] = value;
  }
  return changed;
}

export function sameValues(left: TokenValues, right: TokenValues) {
  const keys = new Set([...Object.keys(left), ...Object.keys(right)]);
  return [...keys].every(key => left[key] === right[key]);
}

export function invalidTokens(tokens: readonly ThemeToken[], values: TokenValues) {
  return tokens.filter(token => !validTokenValue(token, normalizeTokenValue(token, values[token.key] ?? token.value)));
}

/** The CSS custom properties a theme reads, set on the in-desk sample through the DOM style object. */
export function tokenProperties(tokens: readonly ThemeToken[], values: TokenValues): Record<string, string> {
  const properties: Record<string, string> = {};
  for (const token of tokens) {
    const value = normalizeTokenValue(token, values[token.key] ?? token.value);
    if (validTokenValue(token, value)) properties[`--theme-${token.key}`] = value;
  }
  return properties;
}

/** Sample roles: which token, by its key, most likely colours the page, its text, accents and type. */
export interface SampleRoles {surface?: string; text?: string; accent?: string; link?: string; muted?: string;
  bodyFont?: string; headingFont?: string; measure?: string}

const roleKeys: Record<keyof SampleRoles, readonly string[]> = {
  surface: ["surface", "background", "page", "bg"],
  text: ["text", "ink", "foreground", "body"],
  accent: ["accent", "primary", "brand"],
  link: ["link", "links", "accent"],
  muted: ["muted", "secondary", "subtle"],
  bodyFont: ["body-font", "font-body", "font", "text-font"],
  headingFont: ["heading-font", "font-heading", "display-font", "body-font", "font"],
  measure: ["measure", "width", "content-width", "reading-width"],
};
const roleTypes: Record<keyof SampleRoles, ThemeTokenType> = {
  surface: "color", text: "color", accent: "color", link: "color", muted: "color",
  bodyFont: "font", headingFont: "font", measure: "length",
};

export function sampleRoles(tokens: readonly ThemeToken[]): SampleRoles {
  const roles: SampleRoles = {};
  for (const role of Object.keys(roleKeys) as (keyof SampleRoles)[]) {
    roles[role] = roleKeys[role].find(key => tokens.some(token => token.key === key && token.type === roleTypes[role]));
  }
  return roles;
}

/** WCAG 2 contrast ratio between two #rrggbb colours. */
export function contrast(left: string, right: string) {
  const luminance = (hex: string) => {
    const channels = [1, 3, 5].map(index => parseInt(hex.slice(index, index + 2), 16) / 255)
      .map(channel => channel <= 0.03928 ? channel / 12.92 : ((channel + 0.055) / 1.055) ** 2.4);
    return 0.2126 * channels[0] + 0.7152 * channels[1] + 0.0722 * channels[2];
  };
  const [a, b] = [luminance(left), luminance(right)].sort((x, y) => y - x);
  return (a + 0.05) / (b + 0.05);
}
