import type {GeoLocation} from "../security-api";

/** Renders an IP address alongside its offline MaxMind GeoIP / network badge. */
export function IPWithGeo({ip, geo}: {ip?: string; geo?: GeoLocation}) {
  if (!ip) return <>—</>;
  const label = formatGeo(geo);
  return <div className="ps-security-ip-cell">
    <code lang="en">{ip}</code>
    {label && <span className="ps-security-geo" title={formatGeoTooltip(geo)}>{label}</span>}
  </div>;
}

export function formatGeo(geo?: GeoLocation): string {
  if (!geo) return "";
  if (geo.network === "loopback") return "Loopback";
  if (geo.network === "private") return "Private network";
  const parts = [geo.country_code, geo.city || geo.country_name].filter(Boolean);
  return parts.join(" · ");
}

function formatGeoTooltip(geo?: GeoLocation): string {
  if (!geo) return "";
  return [geo.city, geo.subdivision, geo.country_name || geo.country_code, geo.network].filter(Boolean).join(", ");
}

/** Summarizes a User-Agent string into a concise scannable label, keeping the full text in title. */
export function UserAgentCell({ua, fallback}: {ua?: string; fallback?: string}) {
  const value = (ua ?? "").trim();
  if (!value) return <span className="ps-muted">{fallback || "—"}</span>;
  const summary = summarizeUA(value);
  return <span className="ps-security-ua" title={value} lang="en">{summary}</span>;
}

export function summarizeUA(ua: string): string {
  const lower = ua.toLowerCase();
  for (const [needle, label] of [
    ["gptbot", "GPTBot"], ["claudebot", "ClaudeBot"], ["googlebot", "Googlebot"],
    ["bingbot", "Bingbot"], ["bytespider", "Bytespider"], ["ahrefsbot", "AhrefsBot"],
    ["semrushbot", "SemrushBot"], ["curl/", "curl"], ["python-requests", "python-requests"],
    ["go-http-client", "Go HTTP"], ["wget/", "Wget"], ["nmap", "Nmap"], ["sqlmap", "sqlmap"],
  ] as const) {
    if (lower.includes(needle)) return label;
  }
  const browser = ua.includes("Edg/") ? "Edge" : ua.includes("OPR/") ? "Opera" : ua.includes("Firefox/") ? "Firefox"
    : ua.includes("Chrome/") ? "Chrome" : ua.includes("Safari/") ? "Safari" : "";
  const os = ua.includes("Android") ? "Android" : ua.includes("iPhone") ? "iOS" : ua.includes("iPad") ? "iPadOS"
    : ua.includes("Windows") ? "Windows" : ua.includes("Mac OS X") ? "macOS" : ua.includes("Linux") ? "Linux" : "";
  if (browser && os) return `${browser} · ${os}`;
  if (browser) return browser;
  return ua.length > 42 ? `${ua.slice(0, 40)}…` : ua;
}
