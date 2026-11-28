import type {GateEvent, GatePolicy, GateProtection, RoleAdoption} from "./security-api";

// The pure parts of the Security screens, kept apart from React for the unit tests.

/** One trimmed, non-empty entry per line of a textarea. */
export function lines(text: string): string[] {
  return text.split(/\r?\n/).map(line => line.trim()).filter(Boolean);
}

/** A copy of the policy with some protection settings changed, in schema 2. */
export function withProtection(policy: GatePolicy, patch: Partial<GateProtection>): GatePolicy | undefined {
  if (!policy.protection) return undefined;
  return {...policy, schema_version: 2, protection: {...policy.protection, ...patch}};
}

/** A copy of the policy in another mode. */
export function withMode(policy: GatePolicy, mode: GatePolicy["mode"]): GatePolicy {
  return {...policy, mode};
}

/** Firewall rule events by action, newest first, optionally only one action. */
export function filterEvents(events: readonly GateEvent[], action: string): GateEvent[] {
  return events.filter(event => !action || event.action === action);
}

export function eventCounts(events: readonly GateEvent[]): Record<string, number> {
  const counts: Record<string, number> = {};
  for (const event of events) counts[event.action] = (counts[event.action] ?? 0) + 1;
  return counts;
}

/** Accounts and authenticators across every role. */
export function adoptionTotals(roles: readonly RoleAdoption[]): {users: number; authenticator: number; linked: number} {
  return roles.reduce((sum, role) => ({users: sum.users + role.users, authenticator: sum.authenticator + role.authenticator, linked: sum.linked + role.linked_sign_in}),
    {users: 0, authenticator: 0, linked: 0});
}

/** A whole percentage, never rounded up to 100 while something is missing. */
export function percent(part: number, total: number): number {
  if (total <= 0) return 0;
  const value = Math.round(part * 100 / total);
  return part < total ? Math.min(value, 99) : value;
}

/** A whole number within bounds, or NaN. */
export function whole(value: string, min: number, max: number): number {
  if (!/^\d{1,6}$/.test(value.trim())) return NaN;
  const number = Number(value.trim());
  return number >= min && number <= max ? number : NaN;
}

/** The sign-in policy's fields with their bounds, in screen order. */
export const signInFields = [
  {key: "window_minutes", min: 1, max: 1440},
  {key: "account_attempts", min: 3, max: 100},
  {key: "source_attempts", min: 5, max: 1000},
  {key: "reset_account_attempts", min: 1, max: 100},
  {key: "reset_source_attempts", min: 5, max: 1000},
  {key: "reset_confirm_attempts", min: 5, max: 1000},
] as const;

/** Gate's own bounds for its traffic controls (Protection.validate in Aegrail Gate). */
export const gateRateFields = [
  {key: "requests_per_minute", min: 1, max: 100000},
  {key: "not_found_per_minute", min: 0, max: 10000},
  {key: "crawler_requests_per_minute", min: 0, max: 100000},
  {key: "crawler_not_found_per_minute", min: 0, max: 10000},
] as const;
export const gateLoginFields = [
  {key: "login_failures", min: 1, max: 100},
  {key: "reset_attempts", min: 0, max: 100},
  {key: "window_minutes", min: 1, max: 1440},
  {key: "lockout_minutes", min: 1, max: 10080},
] as const;

/** Whether an attempt scope counts client addresses (all *source scopes and new passwords). */
export const isAddressScope = (scope: string) => scope === "source" || scope.endsWith("-source") || scope === "password-reset-confirm";

/** Locked buckets that count client addresses. */
export function addressLockouts(scopes: Readonly<Record<string, number>>): number {
  return Object.entries(scopes).filter(([scope]) => isAddressScope(scope)).reduce((sum, [, count]) => sum + count, 0);
}

/** Live traffic filtered by Gate action and by text in the address, route or request ID. */
export function filterHits<H extends {action: string; ip?: string; route: string; request_id: string}>(hits: readonly H[], action: string, query: string): H[] {
  const needle = query.trim().toLowerCase();
  return hits.filter(hit => (!action || hit.action === action) &&
    (!needle || `${hit.ip ?? ""} ${hit.route} ${hit.request_id}`.toLowerCase().includes(needle)));
}
