import type {RoutesConnection, RoutesDocument} from "./mail-api";

// The site's mail routes document as an editable draft, and back. The document has the settings
// of a worker's routes file; credentials are only references to files on each worker host, so
// the desk never holds a password or token. Pure functions, unit tested.

export type Transport = "smtp" | "postmark" | "ses" | "mailgun" | "sendgrid";
export type SMTPMode = "starttls" | "implicit" | "plain";

export interface ConnectionDraft {
  key: string; transport: Transport;
  address: string; mode: SMTPMode; username: string; passwordFile: string; allowLocalPlaintext: boolean;
  tokenFile: string; messageStream: string; eventServerID: string; region: string; domain: string; configurationSet: string;
  fromAddress: string; matchReturnPath: boolean; useFallback: boolean;
}
export interface SenderDraft {sender: string; connection: string;}
export interface RoutesDraft {connections: ConnectionDraft[]; defaultKey: string; fallback: string; senders: SenderDraft[];}

export type RoutesProblem =
  | {code: "no-connection"} | {code: "key"; key: string} | {code: "duplicate-key"; key: string} | {code: "default"}
  | {code: "fallback"} | {code: "address"; key: string} | {code: "credentials"; key: string} | {code: "absolute"; key: string}
  | {code: "sendgrid"; key: string} | {code: "mailgun"; key: string} | {code: "event-server"; key: string} | {code: "region"; key: string} | {code: "configuration-set"; key: string} | {code: "token"; key: string} | {code: "plain"; key: string} | {code: "use-fallback"; key: string}
  | {code: "sender"; sender: string} | {code: "duplicate-sender"; sender: string} | {code: "sender-connection"; sender: string};

export const connectionKey = /^[a-z][a-z0-9_-]{0,31}$/;

export function emptyConnection(key = ""): ConnectionDraft {
  return {key, transport: "smtp", address: "", mode: "starttls", username: "", passwordFile: "", allowLocalPlaintext: false,
    tokenFile: "", messageStream: "", eventServerID: "", region: "", domain: "", configurationSet: "", fromAddress: "", matchReturnPath: false, useFallback: false};
}

export function draftFromDocument(document?: RoutesDocument): RoutesDraft {
  if (!document) return {connections: [], defaultKey: "", fallback: "", senders: []};
  const connections = Object.entries(document.connections ?? {}).map(([key, c]): ConnectionDraft => ({
    key, transport: c.transport === "postmark" ? "postmark" : c.transport === "ses" ? "ses" : c.transport === "mailgun" ? "mailgun" : c.transport === "sendgrid" ? "sendgrid" : "smtp", address: c.address ?? "", mode: c.mode ?? "starttls",
    username: c.username ?? "", passwordFile: c.password_file ?? "", allowLocalPlaintext: Boolean(c.allow_local_plaintext),
    tokenFile: c.token_file ?? "", messageStream: c.message_stream ?? "", eventServerID: c.event_server_id === undefined ? "" : String(c.event_server_id), region: c.region ?? "", domain: c.domain ?? "", configurationSet: c.configuration_set ?? "", fromAddress: c.from_address ?? "",
    matchReturnPath: Boolean(c.match_return_path), useFallback: Boolean(c.use_fallback),
  })).sort((a, b) => a.key.localeCompare(b.key));
  const senders = Object.entries(document.senders ?? {}).map(([sender, connection]) => ({sender, connection}))
    .sort((a, b) => a.sender.localeCompare(b.sender));
  return {connections, defaultKey: document.default ?? "", fallback: document.fallback ?? "", senders};
}

/** The stored document. Optional settings are left out rather than empty: the server refuses nulls. */
export function documentFromDraft(draft: RoutesDraft): RoutesDocument {
  const connections: Record<string, RoutesConnection> = {};
  for (const c of draft.connections) {
    const out: RoutesConnection = {};
    if (c.transport === "sendgrid") {
      out.transport = "sendgrid";
      out.region = c.region.trim();
      if (c.tokenFile.trim()) out.token_file = c.tokenFile.trim();
    } else if (c.transport === "mailgun") {
      out.transport = "mailgun";
      out.region = c.region.trim();
      out.domain = c.domain.trim();
      if (c.tokenFile.trim()) out.token_file = c.tokenFile.trim();
    } else if (c.transport === "ses") {
      out.transport = "ses";
      out.region = c.region.trim();
      if (c.configurationSet.trim()) out.configuration_set = c.configurationSet.trim();
    } else if (c.transport === "postmark") {
      out.transport = "postmark";
      if (c.tokenFile.trim()) out.token_file = c.tokenFile.trim();
      if (c.messageStream.trim()) out.message_stream = c.messageStream.trim();
      if (c.eventServerID.trim()) out.event_server_id = Number(c.eventServerID.trim());
    } else {
      out.address = c.address.trim();
      if (c.mode !== "starttls") out.mode = c.mode;
      if (c.username.trim()) out.username = c.username.trim();
      if (c.passwordFile.trim()) out.password_file = c.passwordFile.trim();
      if (c.mode === "plain" && c.allowLocalPlaintext) out.allow_local_plaintext = true;
      if (c.matchReturnPath && c.fromAddress.trim()) out.match_return_path = true;
    }
    if (c.fromAddress.trim()) out.from_address = c.fromAddress.trim();
    if (c.useFallback) out.use_fallback = true;
    connections[c.key.trim()] = out;
  }
  const document: RoutesDocument = {version: 1, default: draft.defaultKey, connections};
  if (draft.fallback) document.fallback = draft.fallback;
  const senders = draft.senders.filter(s => s.sender.trim());
  if (senders.length) document.senders = Object.fromEntries(senders.map(s => [s.sender.trim(), s.connection]));
  return document;
}

/** Absolute paths of any worker host: /run/secrets/smtp, C:\secrets\smtp or \\host\share\smtp. */
export function absoluteReference(path: string): boolean {
  return path.startsWith("/") || path.startsWith("\\\\") || /^[A-Za-z]:[\\/]/.test(path);
}

const hostAndPort = /^(\[[0-9A-Fa-f:.]+\]|[A-Za-z0-9.-]+):([1-9][0-9]{0,4})$/;
const mailbox = /^[^\s@<>()",;:]+@[^\s@<>()",;:]+$/;

/** Validates one connection in isolation (used inline in ConnectionForm before keeping it). */
export function connectionProblems(c: ConnectionDraft, takenKeys: readonly string[], fallback: string): RoutesProblem[] {
  const problems: RoutesProblem[] = [];
  const key = c.key.trim();
  if (!connectionKey.test(key)) problems.push({code: "key", key});
  else if (takenKeys.includes(key)) problems.push({code: "duplicate-key", key});
  if (c.transport === "sendgrid") {
    if (!["us", "eu"].includes(c.region.trim()) || !c.tokenFile.trim()) problems.push({code: "sendgrid", key});
    else if (!absoluteReference(c.tokenFile.trim())) problems.push({code: "absolute", key});
  } else if (c.transport === "mailgun") {
    if (!["us", "eu", "au"].includes(c.region.trim()) ||
        !/^(?=.{1,253}$)[a-z0-9]+(?:[a-z0-9-]*[a-z0-9])?(?:\.[a-z0-9]+(?:[a-z0-9-]*[a-z0-9])?)*$/.test(c.domain.trim()) ||
        !c.tokenFile.trim()) problems.push({code: "mailgun", key});
    else if (!absoluteReference(c.tokenFile.trim())) problems.push({code: "absolute", key});
  } else if (c.transport === "ses") {
    if (c.region.trim().length > 64 || !/^[a-z0-9]+(?:-[a-z0-9]+)+$/.test(c.region.trim())) problems.push({code: "region", key});
    if (c.configurationSet.trim() && !/^[a-zA-Z0-9_-]{1,64}$/.test(c.configurationSet.trim())) problems.push({code: "configuration-set", key});
  } else if (c.transport === "postmark") {
    if (c.eventServerID.trim() && (!/^[1-9][0-9]*$/.test(c.eventServerID.trim()) || !Number.isSafeInteger(Number(c.eventServerID.trim())))) problems.push({code: "event-server", key});
    if (!c.tokenFile.trim()) problems.push({code: "token", key});
    else if (!absoluteReference(c.tokenFile.trim())) problems.push({code: "absolute", key});
  } else {
    if (!hostAndPort.test(c.address.trim())) problems.push({code: "address", key});
    if (Boolean(c.username.trim()) !== Boolean(c.passwordFile.trim())) problems.push({code: "credentials", key});
    else if (c.passwordFile.trim() && !absoluteReference(c.passwordFile.trim())) problems.push({code: "absolute", key});
    if (c.mode === "plain" && (!c.allowLocalPlaintext || c.username.trim())) problems.push({code: "plain", key});
  }
  if (c.useFallback && (!fallback || fallback === key)) problems.push({code: "use-fallback", key});
  return problems;
}

/** Updates fallback and clears orphaned useFallback flags on connections that can no longer use it. */
export function withFallback(draft: RoutesDraft, fallback: string): RoutesDraft {
  return {
    ...draft,
    fallback,
    connections: draft.connections.map(c =>
      c.useFallback && (!fallback || c.key === fallback) ? {...c, useFallback: false} : c),
  };
}

/** Removes a connection and cleans up defaultKey, fallback, and orphaned useFallback flags. */
export function withoutConnection(draft: RoutesDraft, index: number): RoutesDraft {
  const key = draft.connections[index]?.key;
  const remaining = draft.connections.filter((_, i) => i !== index);
  const nextDefault = draft.defaultKey === key ? (remaining.length === 1 ? remaining[0].key : "") : draft.defaultKey;
  const nextFallback = draft.fallback === key || draft.fallback === nextDefault ? "" : draft.fallback;
  return withFallback({...draft, connections: remaining, defaultKey: nextDefault}, nextFallback);
}

/** What the server would refuse, found before saving; the server checks everything again. */
export function draftProblems(draft: RoutesDraft): RoutesProblem[] {
  const problems: RoutesProblem[] = [];
  if (draft.connections.length === 0) return [{code: "no-connection"}];
  const keys = new Set<string>();
  for (const c of draft.connections) {
    const key = c.key.trim();
    problems.push(...connectionProblems(c, [...keys], draft.fallback));
    keys.add(key);
  }
  if (!keys.has(draft.defaultKey)) problems.push({code: "default"});
  if (draft.fallback && (draft.fallback === draft.defaultKey || !keys.has(draft.fallback))) problems.push({code: "fallback"});
  const senders = new Set<string>();
  for (const s of draft.senders) {
    const sender = s.sender.trim();
    if (!sender) continue;
    if (!mailbox.test(sender)) problems.push({code: "sender", sender});
    else {
      const [local, domain] = sender.split("@");
      const normalized = local + "@" + domain.toLowerCase();
      if (senders.has(normalized)) problems.push({code: "duplicate-sender", sender});
      senders.add(normalized);
    }
    if (!keys.has(s.connection)) problems.push({code: "sender-connection", sender: s.sender});
  }
  return problems;
}

/** Whether the document references a credential file for the connection: "set" or "not set". */
export function credentialSet(c: ConnectionDraft): boolean {
  return (c.transport === "postmark" || c.transport === "mailgun" || c.transport === "sendgrid") ? Boolean(c.tokenFile.trim()) : Boolean(c.passwordFile.trim());
}
