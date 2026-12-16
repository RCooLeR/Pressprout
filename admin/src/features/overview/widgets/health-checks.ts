import {mailWorkerStaleAfter} from "../../mail/mail-api";
import type {BackupStatus, CalendarItem, MailHealth, Page, SiteHealth, ThemeSelection, TraceSamples} from "../overview-api";
import type {OverviewMessage} from "../overview-messages";

// The rules behind each Site health row: what a response means and how serious it is. They are
// kept apart from the widget so they can be tested without a browser.

export type HealthLevel = "good" | "recommended" | "critical";

export interface HealthResult {
  level: HealthLevel;
  message: OverviewMessage;
  values?: Record<string, string | number>;
  /** An instant the message shows as a date. */
  at?: string;
}

/** A complete backup older than this is worth a reminder. */
export const backupAgeDays = 7;

const engineNames: Record<SiteHealth["database"]["engine"], string> = {postgres: "PostgreSQL", mysql: "MySQL", mariadb: "MariaDB"};

export function schemaCheck({schema}: SiteHealth): HealthResult {
  if (schema.dirty) return {level: "critical", message: "Version {version} is marked dirty. Repair it before the next migration.", values: {version: schema.version}};
  if (schema.version !== schema.required) {
    return {level: "critical", message: "The database is at version {version}; this build requires {required}.", values: {version: schema.version, required: schema.required}};
  }
  return {level: "good", message: "Version {version}, as this build requires", values: {version: schema.version}};
}

export function databaseCheck({database}: SiteHealth): HealthResult {
  return {level: "good", message: "{engine} {version}", values: {engine: engineNames[database.engine] ?? database.engine, version: database.server_version}};
}

export function backupsCheck(status: BackupStatus, now: number): HealthResult {
  if (!status.configured) return {level: "recommended", message: "No backup folder is set for the desk."};
  if (!status.available) return {level: "critical", message: "The backup folder cannot be read."};
  const latest = status.latest_complete_at ?? status.items.filter(item => item.state === "complete" && item.this_site && item.created_at)
    .map(item => item.created_at as string).sort().at(-1);
  if (!latest) return {level: "recommended", message: "No backup manifest for this site yet."};
  const old = now - Date.parse(latest) > backupAgeDays * 86_400_000;
  return {level: old ? "recommended" : "good", message: "Latest backup manifest: {date}", at: latest};
}

export function mailCheck(health: MailHealth): HealthResult {
  const unknown = health.counts.unknown ?? 0;
  const failed = health.counts.failed ?? 0;
  const since = Date.parse(health.checked_at) - mailWorkerStaleAfter;
  const active = health.workers.filter(worker => Date.parse(worker.reported_at) >= since);
  if (active.length === 0) return {level: "recommended", message: "No mail worker has reported recently."};
  if (active.every(worker => !worker.transport?.configuration || worker.transport.configuration === "none")) {
    return {level: "recommended", message: "The mail workers have no transport configured."};
  }
  if (unknown > 0 || failed > 0) return {level: "recommended", message: "Unknown outcome: {unknown} · Failed: {failed}", values: {unknown, failed}};
  return {level: "good", message: "Workers reporting: {count}", values: {count: active.length}};
}

export function themeCheck(selection: ThemeSelection): HealthResult {
  if (!selection.active) return {level: "good", message: "The built-in default theme"};
  return {level: "good", message: "{theme} {version}", values: {theme: selection.active.id, version: selection.active.version}};
}

export function tracesCheck(samples: TraceSamples): HealthResult {
  if (!samples.enabled) return {level: "good", message: "Sampling is off."};
  return {level: "good", message: "Sampling is on. Recent samples: {count}", values: {count: samples.items?.length ?? 0}};
}

export function publicationsCheck(page: Page<CalendarItem>, days: number): HealthResult {
  const failed = page.items?.length ?? 0;
  if (failed === 0) return {level: "good", message: "None failed in the last {days} days", values: {days}};
  return {level: "critical", message: "Failed in the last {days} days: {count}", values: {days, count: `${failed}${page.next ? "+" : ""}`}};
}
