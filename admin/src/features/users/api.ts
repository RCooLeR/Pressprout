import {api, APIError} from "../../api";
import type {ContentType, SiteUserGrant} from "../../api";
import {catalogResponses} from "../../desk/catalog-pages";

// The users and account endpoints the feature calls. Every capability check stays on the server:
// these screens only hide what the session says the reader cannot do.

export type {SiteUserGrant};
export interface Grant {role: string; locale?: string; grants?: SiteUserGrant[];}
export interface ManagedUser extends Grant {
  user_id: string; username: string; display_name?: string; version: number;
  grants?: SiteUserGrant[];
  authenticator?: boolean; linked_sign_in?: boolean;
  active_sessions?: number; active_personal_keys?: number; active_agent_connections?: number;
  credentials_revoked?: boolean;
}
export interface Page<T> {items: T[]; next?: string;}
export interface CustomRole {id: string; label: string; capabilities: string[]; version: number;}
export interface BuiltInRole {id: string; label: string; capabilities: string[]; scope: "site-wide" | "locale" | "garden" | "any";}
export interface CapabilityMatrix {capabilities: string[]; roles: BuiltInRole[];}
export interface RoleCounts {total: number; roles: {role: string; count: number}[];}
export interface GrantChange {version: number; actor_id: string; changed_at: string; before: Grant; after: Grant;}
export interface AccountSession {id: string; signed_in_at: string; expires_at: string; current: boolean;}
export interface AccountFederation {enabled: boolean; linked: boolean; direct_provider?: string; social_providers?: string[]; callback_url?: string;}
export interface AuthenticatorStatus {available: boolean; enabled: boolean; recovery_codes_remaining?: number;}
export interface NetworkSite {site_id: string; display_name: string; public_origin: string; desk_origin: string; provision_state?: string;}

const query = (values: Record<string, string | number | undefined>) => {
  const params = new URLSearchParams();
  for (const [key, value] of Object.entries(values)) if (value !== undefined && value !== "") params.set(key, String(value));
  const text = params.toString();
  return text ? "?" + text : "";
};

export const listUsers = (filter: {prefix?: string; q?: string; role?: string; after?: string; limit: number}, signal?: AbortSignal) =>
  api<Page<ManagedUser>>("/users" + query(filter), "GET", undefined, undefined, signal);
interface DisplayName {version: number; display_name: string;}
export const readDisplayName = () => api<DisplayName>("/session/display-name");
export const saveDisplayName = (name: string, version: number) => api<DisplayName>("/session/display-name", "PUT", {display_name:name, expected_version:version});
export const countUsers = (signal?: AbortSignal) => api<RoleCounts>("/users/counts", "GET", undefined, undefined, signal);
export const readUser = (id: string, signal?: AbortSignal) =>
  api<ManagedUser>("/users/" + encodeURIComponent(id), "GET", undefined, undefined, signal);
/** A first password, or an invitation address whose mailed link lets the holder choose one. */
export const createUser = (input: {username: string; password?: string; invite_email?: string; role?: string; locale?: string; grants?: SiteUserGrant[]}, locale?: string, signal?: AbortSignal) =>
  api<ManagedUser>("/users", "POST", input, undefined, signal, locale ? {acceptLanguage: locale} : undefined);
/** Mails the account a password reset link in the operator's desk language. */
export const sendPasswordReset = (id: string, locale: string, signal?: AbortSignal) =>
  api<{sent: true}>("/users/" + encodeURIComponent(id) + "/password-reset", "POST", {}, undefined, signal, {acceptLanguage: locale});
export const saveGrant = (user: ManagedUser, grant: (Grant | {grants: SiteUserGrant[]}) & {revoke_credentials?: boolean}, signal?: AbortSignal) =>
  api<ManagedUser>("/users/" + encodeURIComponent(user.user_id) + "/grant", "PUT", grant, user.version, signal);
export const listGrantTypes = (signal?: AbortSignal) =>
  api<Page<ContentType>>("/types" + query({limit: 100}), "GET", undefined, undefined, signal).then(page => page.items ?? []);
export const listCustomRoles = (after: string, signal?: AbortSignal) =>
  api<Page<CustomRole>>("/users/roles" + query({limit: 100, after}), "GET", undefined, undefined, signal);
export const readCapabilities = (signal?: AbortSignal) => api<CapabilityMatrix>("/users/capabilities", "GET", undefined, undefined, signal);
export const listGrantHistory = (id: string, before: string, signal?: AbortSignal) =>
  api<Page<GrantChange>>("/users/" + encodeURIComponent(id) + "/grant-history" + query({limit: 25, before}), "GET", undefined, undefined, signal);

export interface ArticleAccessAction {
  action: string;
  allowed: boolean;
  grant_ordinals?: number[];
  reason?: string;
}
export interface ArticleAccessCheck {
  user_id: string;
  username: string;
  content_id: string;
  title: string;
  garden_id: string;
  locale: string;
  type_id: string;
  owner_id: string;
  published: boolean;
  trashed: boolean;
  group_locales: string[];
  actions: ArticleAccessAction[];
}
export interface GardenManagedUser {
  user_id: string;
  username: string;
  display_name?: string;
  version: number;
  grants: SiteUserGrant[];
  has_other_access: boolean;
  active_sessions?: number;
  active_personal_keys?: number;
  active_agent_connections?: number;
  credentials_revoked?: boolean;
}
export interface GardenAssignableRoles {
  built_in: string[];
  custom: CustomRole[];
}
export interface CheckAccessArticleOption {
  content_id: string;
  title: string;
  locale: string;
  type_key: string;
}
export const checkUserArticleAccess = (userID: string, contentID: string, signal?: AbortSignal) =>
  api<ArticleAccessCheck>("/users/" + encodeURIComponent(userID) + "/check-access" + query({content_id: contentID}), "GET", undefined, undefined, signal);
export const searchCheckAccessArticles = (q: string, signal?: AbortSignal) =>
  api<Page<CheckAccessArticleOption>>("/content" + query({limit: 20, q: q.trim() || undefined}), "GET", undefined, undefined, signal).then(page => page.items ?? []);
export const listGardenUsers = (gardenID: string, filter: {search?: string; has_access?: string; after?: string; limit: number}, signal?: AbortSignal) =>
  api<Page<GardenManagedUser>>("/gardens/" + encodeURIComponent(gardenID) + "/users" + query(filter), "GET", undefined, undefined, signal);
export const getGardenUser = (gardenID: string, userID: string, signal?: AbortSignal) =>
  api<GardenManagedUser>("/gardens/" + encodeURIComponent(gardenID) + "/users/" + encodeURIComponent(userID), "GET", undefined, undefined, signal);
export const setGardenUserGrants = (gardenID: string, user: GardenManagedUser, grants: SiteUserGrant[], revokeCredentials?: boolean, signal?: AbortSignal) =>
  api<GardenManagedUser>("/gardens/" + encodeURIComponent(gardenID) + "/users/" + encodeURIComponent(user.user_id) + "/grants", "PUT",
    revokeCredentials ? {grants, revoke_credentials: true} : {grants}, user.version, signal);
export const listGardenAssignableRoles = (gardenID: string, signal?: AbortSignal) =>
  api<GardenAssignableRoles>("/gardens/" + encodeURIComponent(gardenID) + "/roles", "GET", undefined, undefined, signal);
export const listNetworkSites = (after: string, signal?: AbortSignal) =>
  api<Page<NetworkSite>>("/network/sites" + query({limit: 100, after}), "GET", undefined, undefined, signal);

export async function readSessions(signal?: AbortSignal): Promise<Page<AccountSession>> {
  const items: AccountSession[] = [];
  for await (const page of catalogResponses<Page<AccountSession>>("/session/sessions", signal)) {
    items.push(...page.items);
  }
  return {items};
}
export const endOtherSessions = () => api<{ended: number}>("/session/sessions", "DELETE");
export const endSession = (id: string) => api<null>("/session/sessions/" + encodeURIComponent(id), "DELETE");
export const replaceRecoveryCodes = (password: string, code: string) =>
  api<{recovery_codes: string[]}>("/session/authenticator/recovery-codes", "POST", {password, code});
export const changePassword = (current: string, password: string) =>
  api<null>("/session/password", "PUT", {current_password: current, password});
export const readAuthenticator = (signal?: AbortSignal) => api<AuthenticatorStatus>("/session/authenticator", "GET", undefined, undefined, signal);
export const disableAuthenticator = (password: string, code: string) => api<null>("/session/authenticator", "DELETE", {password, code});
export const readFederation = (signal?: AbortSignal) => api<AccountFederation>("/session/federation", "GET", undefined, undefined, signal);
export const unlinkFederation = (password: string) => api<null>("/session/federation", "DELETE", {password});
/** Starts linking an identity: the browser then opens the provider's address. */
export const startFederationLink = (password: string, provider?: string) =>
  api<{authorization_url: string}>("/session/federation/link", "POST", provider ? {password, provider} : {password});

export interface RecoveryEmailStatus {available: boolean; email?: string; pending?: {email: string; expires_at: string};}
export const readRecoveryEmail = (signal?: AbortSignal) => api<RecoveryEmailStatus>("/session/recovery-email", "GET", undefined, undefined, signal);
export const requestRecoveryEmail = (password: string, email: string, acceptLanguage: string) =>
  api<{pending: {email: string; expires_at: string}}>("/session/recovery-email", "PUT", {password, email}, undefined, undefined, {acceptLanguage});
export const cancelRecoveryEmailChange = (password: string) => api<null>("/session/recovery-email", "DELETE", {password, pending_only: true});
export const removeRecoveryEmail = (password: string) => api<null>("/session/recovery-email", "DELETE", {password});

/** The account's notification choices (AccountNotifications in openapi.json). */
export interface NotificationSwitch {key: string; enabled: boolean;}
export interface AccountNotifications {
  available: boolean; version: number; email?: string; locale?: string; recovery_address: boolean; notifications: NotificationSwitch[];
}
export const readNotifications = (signal?: AbortSignal) => api<AccountNotifications>("/session/notifications", "GET", undefined, undefined, signal);
export const saveNotifications = (input: {expected_version: number; email: string; locale: string; notifications: NotificationSwitch[]; password?: string}) =>
  api<AccountNotifications>("/session/notifications", "PUT", input);

export interface RoleChange extends CustomRole {signed_out: number;}
export const createRole = (input: {id: string; label: string; capabilities: string[]}) => api<CustomRole>("/users/roles", "POST", input);
export const updateRole = (role: CustomRole, input: {label: string; capabilities: string[]}) =>
  api<RoleChange>("/roles/" + encodeURIComponent(role.id), "PUT", input, role.version);
export const deleteRole = (role: CustomRole) => api<null>("/roles/" + encodeURIComponent(role.id), "DELETE", undefined, role.version);

export interface AccountActivity {
  id: string; action: string; created_at: string;
  actor_id?: string; actor_username?: string; user_id?: string; username?: string; role_id?: string;
  details: {label?: string; capabilities?: string[]; previous_label?: string; previous_capabilities?: string[]; signed_out?: number; notified?: boolean; remaining?: number; content_id?: string; previous_owner_id?: string};
}
export const listActivity = (filter: {user?: string; kind?: "role" | "account"; before?: string; limit?: number}, signal?: AbortSignal) =>
  api<Page<AccountActivity>>("/users/activity" + query({limit: 25, ...filter}), "GET", undefined, undefined, signal);
export const resetAuthenticator = (user: ManagedUser, password: string, code: string, acceptLanguage: string) =>
  api<{notified: boolean}>("/users/" + encodeURIComponent(user.user_id) + "/authenticator", "DELETE", {password, code}, undefined, undefined, {acceptLanguage});

/** The problem type a failed request carries, such as "password-check". */
export function problemType(error: unknown): string {
  if (!(error instanceof APIError)) return "";
  const type = (error.payload as {type?: unknown} | null | undefined)?.type;
  return typeof type === "string" ? type.replace(/^urn:pressprout:problem:/, "") : "";
}

/** A 401 or 403 that means the session itself lost its access, not a failed password check. */
export function accessLost(error: unknown): boolean {
  return error instanceof APIError && (error.status === 401 || error.status === 403) && problemType(error) !== "password-check";
}
