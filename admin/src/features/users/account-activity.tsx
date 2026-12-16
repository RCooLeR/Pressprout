import {useEffect, useRef, useState} from "react";
import type {ReactNode} from "react";
import {errorText} from "../../api";
import {useDeskLanguage, useMessages} from "../../desk-language";
import {deskPlural} from "../../desk-language-packs";
import {listActivity} from "./api";
import type {AccountActivity as Entry} from "./api";
import {identityMessages, signedOutAccounts} from "./identity-messages";
import {useCapabilityLabel} from "./use-roles";

// The account audit, newest first: custom role changes, and changes to how one account signs in
// or recovers access. Loads when opened, and again when `revision` changes after a write here.
export function AccountActivity({title, filter, revision, deny}: {
  title: string; filter: {user?: string; kind?: "role" | "account"}; revision: number; deny: (error: unknown) => boolean;
}) {
  const ti = useMessages(identityMessages);
  const {locale} = useDeskLanguage();
  const capabilityLabel = useCapabilityLabel();
  const [opened, setOpened] = useState(false);
  const [entries, setEntries] = useState<Entry[]>([]);
  const [next, setNext] = useState("");
  const [pending, setPending] = useState(false);
  const [problem, setProblem] = useState("");
  const read = useRef<AbortController>(undefined);

  const load = async (before = "") => {
    read.current?.abort();
    const request = new AbortController();
    read.current = request;
    setPending(true);
    setProblem("");
    if (!before) { setEntries([]); setNext(""); }
    try {
      const page = await listActivity({...filter, before: before || undefined}, request.signal);
      if (request.signal.aborted) return;
      setEntries(previous => before ? [...previous, ...page.items] : page.items);
      setNext(page.next ?? "");
    } catch (error) {
      if (!request.signal.aborted && !deny(error)) setProblem(errorText(error));
    } finally {
      if (!request.signal.aborted) setPending(false);
    }
  };
  useEffect(() => {
    if (opened) void load();
    return () => read.current?.abort();
  }, [opened, revision, filter.user, filter.kind]);

  const time = new Intl.DateTimeFormat(locale, {dateStyle: "medium", timeStyle: "short"});
  const capabilities = (names: readonly string[] | undefined) => names?.length ? names.map(capabilityLabel).join(", ") : ti("no capabilities");
  const describe = (entry: Entry): ReactNode => {
    const who = entry.username || ti("an erased account");
    const role = entry.details.label ?? entry.role_id ?? "";
    switch (entry.action) {
      case "role.created": return <>{ti("Created the role {role}", {role})}<div>{ti("Capabilities: {list}", {list: capabilities(entry.details.capabilities)})}</div></>;
      case "role.updated": return <>
        {entry.details.previous_label ? ti("Renamed the role {previous} to {role}", {previous: entry.details.previous_label, role}) : ti("Changed the role {role}", {role})}
        <div>{ti("Capabilities: {list}", {list: capabilities(entry.details.capabilities)})}</div>
        {!!entry.details.signed_out && <div>{deskPlural(locale, signedOutAccounts, entry.details.signed_out)}</div>}
      </>;
      case "role.deleted": return ti("Deleted the role {role}", {role});
      case "account.content_transferred": return ti("Transferred article {article} from {previous} to {username}", {
        article: entry.details.content_id ?? "", previous: entry.details.previous_owner_id ?? "", username: who,
      });
      case "account.authenticator_reset": return <>{ti("Reset the authenticator of {username}", {username: who})}
        <div>{entry.details.notified ? ti("A notice went to their recovery address.") : ti("They have no recovery address.")}</div></>;
      case "account.federation_linked": return ti("{username} linked an organization or social sign-in", {username: who});
      case "account.federation_unlinked": return ti("{username} removed their linked sign-in", {username: who});
      case "account.recovery_email_requested": return ti("{username} asked to use a new recovery address", {username: who});
      case "account.recovery_email_confirmed": return ti("{username} confirmed a recovery address", {username: who});
      case "account.recovery_email_removed": return ti("{username} removed their recovery address", {username: who});
      case "account.recovery_codes_generated": return ti("{username} made new recovery codes", {username: who});
      case "account.recovery_code_used": return <>{ti("{username} signed in with a recovery code", {username: who})}
        <div>{ti("Unused recovery codes left: {count}", {count: String(entry.details.remaining ?? 0)})}</div></>;
      case "account.invited": return ti("Invited {username} by email", {username: who});
      case "account.password_reset_sent": return ti("Sent {username} a password reset link", {username: who});
      default: return entry.action;
    }
  };
  const actor = (entry: Entry) => entry.actor_username || (entry.actor_id ? ti("an erased account") : ti("a local operator command"));
  return <details className="ps-panel ps-users-history ps-users-activity" onToggle={event => setOpened(event.currentTarget.open)}>
    <summary>{title}</summary>
    {opened && <div>
      {pending && <p role="status">{ti("Loading activity…")}</p>}
      {problem && <p role="alert">{ti("Could not load the activity.")} <span lang="en">{problem}</span>{" "}
        <button type="button" className="rc-button" onClick={() => void load(next)}>{ti("Retry")}</button></p>}
      {!pending && !problem && !entries.length && <p>{ti("No activity recorded.")}</p>}
      {!!entries.length && <ol>{entries.map(entry => <li key={entry.id}>
        <time dateTime={entry.created_at}>{time.format(new Date(entry.created_at))}</time> · <bdi>{actor(entry)}</bdi>
        <div>{describe(entry)}</div>
      </li>)}</ol>}
      {next && !problem && <button type="button" className="rc-button" disabled={pending} onClick={() => void load(next)}>{ti("Load more activity")}</button>}
    </div>}
  </details>;
}
