import {api, APIError} from "../../api";

// The Security section's own endpoints (sign-in limits, lockouts, authenticator adoption, IP
// lists) and the Aegrail Gate state endpoint, which answers JSON with Accept: application/json.

export interface FixedLimit {scope: string; attempts: number; window_minutes: number;}
export interface SignInLimits {limits: FixedLimit[];}

export interface LockedAccount {user_id: string; username: string; scope: "account" | "password-reset-account"; attempts: number; limit: number; until: string;}
export interface LockoutReport {checked_at: string; accounts: LockedAccount[]; scopes: Record<string, number>; unscoped: number;}

export interface RoleAdoption {role: string; users: number; authenticator: number; linked_sign_in: number;}
export interface AccountRef {user_id: string; username: string;}
export interface AuthenticatorAdoption {enrollment_available: boolean; roles: RoleAdoption[]; operators_without: AccountRef[]; operators_without_total: number;}
export interface TOTPPolicy {required_roles: string[]; version: number; updated_at?: string; authenticator_configured?: boolean;}

export type IPAction = "allow" | "block";
export interface IPRule {
  id: string; network: string; action: IPAction; note: string; created_at: string;
  created_by?: string; created_by_name?: string; hits?: {count: number; last: string};
  /** When a temporary block ends; absent for permanent entries. */
  expires_at?: string;
}
/** How long a temporary block lasts; "" is permanent. */
export type BlockDuration = "" | "1h" | "24h" | "7d";
export const blockDurations: readonly BlockDuration[] = ["", "1h", "24h", "7d"];

export interface GeoLocation {
  country_code?: string; country_name?: string; subdivision?: string; city?: string; network?: string;
}

/** A persisted run of refused requests from one full address (SecurityEvent in openapi.json). */
export type SecurityEventKind = "ip_blocked" | "rate_limited" | "locked_out";
export const securityEventKinds: readonly SecurityEventKind[] = ["ip_blocked", "rate_limited", "locked_out"];
export interface SecurityEvent {
  id: string; kind: SecurityEventKind; address: string; scope: string; attempts: number; first_at: string; last_at: string;
  sample_method?: string; sample_path?: string; sample_user_agent?: string; geo?: GeoLocation;
}
export interface SecurityEventPage {
  events: SecurityEvent[]; next?: string; retention_days: number; recording: boolean; geoip_configured?: boolean;
  last_24h: Partial<Record<SecurityEventKind, number>>;
}
export interface SecurityEventFilter {kind?: SecurityEventKind | ""; address?: string; before?: string; locale?: string;}
export function securityEvents(filter: SecurityEventFilter, signal?: AbortSignal) {
  const params = new URLSearchParams({limit: "50"});
  for (const [name, value] of Object.entries(filter)) if (value) params.set(name, value);
  return api<SecurityEventPage>(`/security/events?${params}`, "GET", undefined, undefined, signal);
}
export interface IPLists {
  rules: IPRule[]; enforced: boolean; limit_per_list: number; refresh_seconds: number;
  counting_since?: string; client_address?: string;
  transport_peer?: string; trusted_proxies_configured?: boolean; forwarding_headers_ignored?: boolean;
}
export interface GeoIPSettingsData {
  auto_update: boolean; account_id: string; edition: string; interval_hours: number;
  version: number; updated_at?: string;
}
export interface GeoIPDatabaseStatus {
  configured: boolean; loaded: boolean; database_type?: string; built_at?: string;
}
export interface GeoIPUpdaterStatus {
  enabled: boolean; edition: string; interval_seconds: number; license_key_configured: boolean;
  last_check?: string; last_update?: string; released_at?: string; next_check?: string; last_error?: string;
}
export interface GeoIPResponse {
  settings: GeoIPSettingsData;
  database: GeoIPDatabaseStatus;
  updater?: GeoIPUpdaterStatus;
  license_key_writable: boolean;
  license_key_source: "none" | "server_file" | "managed_file";
  updated?: boolean;
  error?: string;
}

export const readGeoIP = (signal?: AbortSignal) => api<GeoIPResponse>("/security/geoip", "GET", undefined, undefined, signal);
export const saveGeoIP = (payload: {expected_version: number; auto_update: boolean; account_id: string; edition: string; interval_hours: number}) =>
  api<GeoIPResponse>("/security/geoip", "PUT", payload);
export const checkGeoIP = () => api<GeoIPResponse>("/security/geoip/check", "POST");
export const saveGeoIPLicenseKey = (license_key: string) => api<GeoIPResponse>("/security/geoip/license-key", "PUT", {license_key});
export const deleteGeoIPLicenseKey = () => api<GeoIPResponse>("/security/geoip/license-key", "DELETE");

export const signInLimits = (signal?: AbortSignal) => api<SignInLimits>("/security/sign-in-limits", "GET", undefined, undefined, signal);
export const lockouts = (signal?: AbortSignal) => api<LockoutReport>("/security/lockouts", "GET", undefined, undefined, signal);
export const clearLockout = (userID: string) => api<null>(`/security/lockouts/${encodeURIComponent(userID)}`, "DELETE");
export const authenticatorAdoption = (signal?: AbortSignal) => api<AuthenticatorAdoption>("/security/authenticators", "GET", undefined, undefined, signal);
export const readTOTPPolicy = (signal?: AbortSignal) => api<TOTPPolicy>("/security/totp-policy", "GET", undefined, undefined, signal);
export const saveTOTPPolicy = (payload: {expected_version: number; required_roles: string[]}) =>
  api<TOTPPolicy>("/security/totp-policy", "PUT", payload);
export const ipLists = (signal?: AbortSignal) => api<IPLists>("/security/ip-rules", "GET", undefined, undefined, signal);
export const addIPRule = (rule: {network: string; action: IPAction; note: string; confirm_own_network?: boolean; duration?: BlockDuration}) =>
  api<IPRule>("/security/ip-rules", "POST", rule);
export const removeIPRule = (id: string) => api<null>(`/security/ip-rules/${encodeURIComponent(id)}`, "DELETE");

/** The problem code of an API error, the part after urn:pressprout:problem:. */
export function problemCode(error: unknown): string {
  if (!(error instanceof APIError)) return "";
  const type = (error.payload as {type?: unknown} | null)?.type;
  return typeof type === "string" ? type.replace(/^urn:pressprout:problem:/, "") : "";
}

/** Whether a save failed because someone saved first. */
export const isConflict = (error: unknown) => error instanceof APIError && error.status === 409;

// Aegrail Gate, as its scoped JSON state describes it (AegrailGateState in openapi.json).

export interface GateProtection {
  rate_enabled: boolean; requests_per_minute: number; not_found_per_minute: number;
  crawler_requests_per_minute: number; crawler_not_found_per_minute: number;
  login_failures: number; reset_attempts: number; window_minutes: number; lockout_minutes: number;
  brute_force: boolean; wordpress_probes: boolean;
  allow_ips: string[]; block_ips: string[]; login_paths: string[]; reset_paths: string[]; ignore_404: string[];
}
export interface GatePolicy {
  schema_version: number; mode: "detect-only" | "enforce";
  exceptions: {rule_id: number; route: string; method: string}[];
  paranoia_level?: number; disabled_rules?: number[]; protection?: GateProtection;
}
export interface GateRevision {version: number; created_at: string; operation: string; policy: GatePolicy;}
export interface GateEvent {time: string; site_id: string; route: string; rule_id: number; action: string; request_id: string;}
/** One completed request in Gate's live traffic: private operator data, kept in memory only. */
export interface GateHit {
  time: string; site_id: string; route: string; method: string; ip?: string; class: string;
  action: string; status: number; rule_id?: number; request_id: string;
  target?: string; user_agent?: string; rule_ids?: number[]; geo?: GeoLocation;
}
/** An address Gate refuses until a time, after too many requests, missing pages or failures. */
export interface GateBlock {ip: string; until: string; reason: string;}
export interface GateRuleInfo {id: number; level?: number; category: string; description: string; status: string; source: string; toggleable: boolean;}
export interface GateDeployment {adapter?: string; public_host?: string; upstream?: string; public_listener?: string; admin_listener?: string; trusted_proxies?: string[];}
export interface GateSetting {name: string; value: string;}
/** A Gate build that exposes live traffic in its JSON state always sends both arrays. */
export interface GateSite {
  id: string; active: GateRevision; history: GateRevision[]; events: GateEvent[];
  traffic?: GateHit[]; blocks?: GateBlock[]; geoip_configured?: boolean;
  catalog?: GateRuleInfo[]; deployment?: GateDeployment; versions?: GateSetting[];
}

/** A refusal from the Gate panel: its answers are plain text, not problem details. */
export class GateError extends Error {
  constructor(readonly status: number, message: string) { super(message); }
}

const gatePath = "/api/v1/security/aegrail-gate";

async function gateRequest(init: RequestInit): Promise<GateSite> {
  const response = await fetch(gatePath, {credentials: "same-origin", ...init, headers: {Accept: "application/json", ...(init.body ? {"Content-Type": "application/json"} : {})}});
  const text = await response.text();
  if (!response.ok) {
    let message = text.trim();
    try { message = (JSON.parse(text) as {title?: string}).title ?? message; } catch { /* plain text */ }
    throw new GateError(response.status, message || `Request failed (${response.status}).`);
  }
  const state = JSON.parse(text) as {sites?: GateSite[]};
  const site = state.sites?.[0];
  if (!site) throw new GateError(response.status, "The firewall reported no site.");
  return site;
}

export const gateState = (signal?: AbortSignal) => gateRequest({method: "GET", signal});

/** Applies a complete policy when the active revision is still expectedVersion. */
export const applyGatePolicy = (siteID: string, expectedVersion: number, policy: GatePolicy) =>
  gateRequest({method: "POST", body: JSON.stringify({site_id: siteID, expected_version: expectedVersion, action: "apply", policy})});

/** Releases one temporary block; the active revision guards against a stale screen. */
export const releaseGateBlock = (siteID: string, expectedVersion: number, ip: string) =>
  gateRequest({method: "POST", body: JSON.stringify({site_id: siteID, expected_version: expectedVersion, action: "unblock-temporary", ip})});
