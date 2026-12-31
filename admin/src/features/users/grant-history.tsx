import {useEffect, useRef, useState} from "react";
import {errorText} from "../../api";
import {useDeskLanguage, useMessages} from "../../desk-language";
import {listGrantHistory} from "./api";
import type {Grant, GrantChange, ManagedUser} from "./api";
import {identityMessages} from "./identity-messages";
import {utcEndsAtToDateInput} from "./roles-model";
import {usersMessages} from "./users-messages";

// Who changed an account's grant through the desk or the managed-grant API, newest first. Loads
// when opened and again after each saved change.
export function GrantHistory({user, timeZone, roleLabel, deny}: {
  user: ManagedUser; timeZone?: string; roleLabel: (id: string) => string; deny: (error: unknown) => boolean;
}) {
  const t = useMessages(usersMessages);
  const ti = useMessages(identityMessages);
  const {locale} = useDeskLanguage();
  const [opened, setOpened] = useState(false);
  const [changes, setChanges] = useState<GrantChange[]>([]);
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
    if (!before) { setChanges([]); setNext(""); }
    try {
      const page = await listGrantHistory(user.user_id, before, request.signal);
      if (request.signal.aborted) return;
      setChanges(previous => before ? [...previous, ...page.items] : page.items);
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
  }, [opened, user.version]);

  const scope = (grant: Grant) => {
    if (Array.isArray(grant.grants)) {
      if (grant.grants.length === 0) return t("No grants");
      return grant.grants.map(g => [
        roleLabel(g.role),
        g.all_locales ? t("All languages") : (g.locales?.join(", ") || ""),
        ...(g.ends_at ? [t("Through {date}", {date: utcEndsAtToDateInput(g.ends_at, timeZone)})] : []),
      ].filter(Boolean).join(" · ")).join("; ");
    }
    if (!grant.role) return t("No grants");
    return [roleLabel(grant.role), grant.locale || t("All languages")].join(" · ");
  };
  const time = new Intl.DateTimeFormat(locale, {dateStyle: "medium", timeStyle: "short"});
  return <details className="ps-panel ps-users-history" onToggle={event => setOpened(event.currentTarget.open)}>
    <summary>{t("Grant history")}</summary>
    {opened && <div>
      {pending && <p role="status">{t("Loading grant history…")}</p>}
      {problem && <p role="alert">{t("Could not load the grant history.")} <span lang="en">{problem}</span>{" "}
        <button type="button" className="rc-button" onClick={() => void load(next)}>{t("Retry")}</button></p>}
      {!pending && !problem && !changes.length && <p>{t("No grant changes recorded.")}</p>}
      {!!changes.length && <ol>{changes.map(change => <li key={String(change.version)}>
        <time dateTime={change.changed_at}>{time.format(new Date(change.changed_at))}</time> · {change.actor_source === "oidc" ? <span lang="en">OIDC</span> : <>{t("Operator")} <code>{change.actor_id}</code></>}
        {(change.before.role || (change.before.grants && change.before.grants.length > 0))
          ? <><div>{t("From {grant}", {grant: scope(change.before)})}</div><div>{t("To {grant}", {grant: scope(change.after)})}</div></>
          : <div>{ti("Account added with {grant}", {grant: scope(change.after)})}</div>}
      </li>)}</ol>}
      {next && !problem && <button type="button" className="rc-button" disabled={pending} onClick={() => void load(next)}>{t("Load more grant history")}</button>}
    </div>}
  </details>;
}
