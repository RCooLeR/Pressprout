import {useEffect, useId, useRef, useState} from "react";
import type {FormEvent} from "react";
import {Notice} from "@rcooler/react-admin";
import {errorText} from "../../api";
import {useDeskLanguage, useMessages} from "../../desk-language";
import {listUsers} from "../users/api";
import type {ManagedUser} from "../users/api";
import {downloadState, formatDownloadDate, isZero} from "./download-format";
import {issueGrant, problemCode} from "./downloads-api";
import type {DownloadDetail, IssuedGrant} from "./downloads-api";
import {downloadsMessages} from "./downloads-messages";

const lifetimes = [900, 3_600, 21_600, 86_400] as const;

// Issue a grant from the desk: a version, a lifetime and, for a download with an account limit,
// the account it binds to. The token comes back once and lives only in this component's state:
// Done clears it, and it is never written to storage, the address or another box.
export function DownloadIssue({canSearch, detail, deny, onDirty, onDone}: {
  canSearch: boolean; detail: DownloadDetail; deny: (error: unknown) => boolean; onDirty: (dirty: boolean) => void; onDone: () => void;
}) {
  const t = useMessages(downloadsMessages);
  const {locale} = useDeskLanguage();
  const field = useId();
  const [open, setOpen] = useState(false);
  const [versionID, setVersionID] = useState("");
  const [ttl, setTtl] = useState<number>(900);
  const [account, setAccount] = useState<ManagedUser>();
  const [directID, setDirectID] = useState("");
  const [busy, setBusy] = useState(false);
  const [problem, setProblem] = useState("");
  const [issued, setIssued] = useState<IssuedGrant>();
  // One key per form opening, kept while the same submission is retried and replaced when it changes.
  const attempt = useRef<{key: string; signature?: string}>({key: ""});
  const opener = useRef<HTMLButtonElement>(null);
  const needsAccount = !isZero(detail.account_download_limit);
  const accountID = canSearch ? account?.user_id : directID.trim();
  const closed = downloadState(detail) !== "active";
  const ready = !closed && !detail.publication_unavailable && detail.versions.some(file => file.version_id === versionID) && (!needsAccount || !!accountID);
  useEffect(() => { onDirty(!!issued); }, [issued, onDirty]);
  useEffect(() => () => onDirty(false), [onDirty]);

  const show = () => {
    attempt.current = {key: crypto.randomUUID()};
    setVersionID(detail.versions[0]?.version_id ?? "");
    setTtl(900);
    setAccount(undefined);
    setDirectID("");
    setProblem("");
    setOpen(true);
  };
  const hide = () => {
    setOpen(false);
    requestAnimationFrame(() => opener.current?.focus());
  };
  const submit = async (event: FormEvent) => {
    event.preventDefault();
    if (busy || !ready) return;
    const signature = JSON.stringify([versionID, ttl, accountID ?? ""]);
    if (attempt.current.signature !== undefined && attempt.current.signature !== signature) attempt.current = {key: crypto.randomUUID()};
    attempt.current.signature = signature;
    setBusy(true);
    setProblem("");
    try {
      const grant = await issueGrant(detail.package_id, {version_id: versionID, idempotency_key: attempt.current.key, ttl_seconds: ttl,
        ...(needsAccount && accountID ? {account_id: accountID} : {})});
      setIssued(grant);
      setOpen(false);
    } catch (error) {
      if (deny(error)) return;
      const code = problemCode(error);
      setProblem(code === "download-grant-key" ? t("The server has no grant key, so grants cannot be issued from the desk.")
        : code === "download-quota" ? t("The grant quota is used up.")
          : code === "idempotency-conflict" ? t("This request was already sent with different details. Close the form and open it again.")
            : code === "download-account" ? t("This account cannot receive a grant for this download.")
              : errorText(error));
    } finally {
      setBusy(false);
    }
  };
  const finish = () => {
    setIssued(undefined);
    onDone();
  };

  if (issued) return <IssuedPanel grant={issued} locale={locale} onDone={finish}/>;
  if (detail.publication_unavailable) return <p className="ps-dl-help">{t("The linked article changed or is no longer public. Create a new download for the current public revision and replace the old links and grants.")}</p>;
  return <div className="ps-dl-issue">
    {!open && <div className="ps-dl-box-actions">
      <button ref={opener} type="button" className="rc-button" disabled={closed || !detail.versions.length} onClick={show}>{t("Issue grant")}</button>
      {closed && <span className="ps-dl-help">{t("A revoked or expired download takes no new grants.")}</span>}
    </div>}
    {open && <form className="ps-dl-issue-form" onSubmit={event => void submit(event)} onKeyDown={event => { if (event.key === "Escape" && !busy) hide(); }}>
      <h3>{t("Issue grant")}</h3>
      {problem && <Notice tone="error" inline><p>{t("Could not issue the grant.")} <span lang="en">{problem}</span></p></Notice>}
      <div className="ps-dl-field">
        <label htmlFor={`${field}-version`}>{t("Version")}</label>
        <select id={`${field}-version`} value={versionID} disabled={busy} onChange={event => setVersionID(event.target.value)}>
          {detail.versions.map(file => <option key={file.version_id} value={file.version_id}>{file.name} · {formatDownloadDate(file.uploaded_at, locale)} · {file.sha256.slice(0, 12)}</option>)}
        </select>
      </div>
      <div className="ps-dl-field">
        <label htmlFor={`${field}-ttl`}>{t("Lifetime")}</label>
        <select id={`${field}-ttl`} value={ttl} disabled={busy} onChange={event => setTtl(Number(event.target.value))}>
          {lifetimes.map(seconds => <option key={seconds} value={seconds}>{seconds === 900 ? t("15 minutes") : seconds === 3_600 ? t("1 hour")
            : seconds === 21_600 ? t("6 hours") : t("24 hours")}</option>)}
        </select>
      </div>
      {needsAccount && !canSearch && <div className="ps-dl-field">
        <label htmlFor={`${field}-account`}>{t("Account ID")}</label>
        <input id={`${field}-account`} value={directID} disabled={busy} autoComplete="off" required
          pattern="[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}" onChange={event => setDirectID(event.target.value.trim())}/>
      </div>}
      {needsAccount && canSearch && <AccountPicker account={account} disabled={busy} onPick={setAccount}/>}
      <div className="ps-dl-box-actions">
        <button type="submit" className="rc-button rc-button-primary" disabled={busy || !ready}>{busy ? t("Issuing…") : t("Issue grant")}</button>
        <button type="button" className="rc-button" disabled={busy} onClick={hide}>{t("Cancel")}</button>
      </div>
    </form>}
  </div>;
}

// The account the grant binds to, found by username prefix among the site's users.
function AccountPicker({account, disabled, onPick}: {account?: ManagedUser; disabled: boolean; onPick: (user: ManagedUser) => void}) {
  const t = useMessages(downloadsMessages);
  const field = useId();
  const [search, setSearch] = useState("");
  const [results, setResults] = useState<ManagedUser[]>();
  const [problem, setProblem] = useState("");
  useEffect(() => {
    const request = new AbortController();
    setProblem("");
    const timer = setTimeout(() => {
      listUsers({prefix: search.trim(), limit: 8}, AbortSignal.any([request.signal, AbortSignal.timeout(15_000)])).then(found => {
        if (!request.signal.aborted) setResults(found.items);
      }, error => {
        if (!request.signal.aborted) setProblem(errorText(error));
      });
    }, 250);
    return () => { clearTimeout(timer); request.abort(); };
  }, [search]);
  return <fieldset className="ps-dl-accounts" disabled={disabled}>
    <legend>{t("Account")}</legend>
    <label htmlFor={`${field}-search`}>{t("Search accounts")}</label>
    <input id={`${field}-search`} type="search" value={search} autoComplete="off" onChange={event => setSearch(event.target.value)}/>
    <p className="ps-dl-help">{account ? t("Selected: {name}", {name: account.username}) : t("Search by username and choose the account this grant is for.")}</p>
    {problem && <p className="ps-dl-error" role="alert">{problem}</p>}
    {results && !results.length && !problem && <p className="ps-dl-help">{t("No accounts match this search.")}</p>}
    {!!results?.length && <ul className="ps-dl-account-list">{results.map(user => <li key={user.user_id}>
      <label><input type="radio" name={`${field}-account`} checked={account?.user_id === user.user_id} onChange={() => onPick(user)}/> <bdi>{user.username}</bdi></label>
    </li>)}</ul>}
  </fieldset>;
}

// The one-time panel. Select-all on focus makes a manual copy easy when the clipboard is refused.
function IssuedPanel({grant, locale, onDone}: {grant: IssuedGrant; locale: string; onDone: () => void}) {
  const t = useMessages(downloadsMessages);
  const field = useId();
  const [copied, setCopied] = useState<"" | "yes" | "no">("");
  const token = useRef<HTMLInputElement>(null);
  useEffect(() => { token.current?.focus(); token.current?.select(); }, []);
  const copy = async () => {
    try {
      await navigator.clipboard.writeText(grant.token);
      setCopied("yes");
    } catch {
      token.current?.select();
      setCopied("no");
    }
  };
  return <section className="ps-dl-issued" aria-labelledby={`${field}-title`}>
    <h3 id={`${field}-title`}>{t("Grant issued")}</h3>
    <Notice tone="warning" inline><p>{t("Copy the token now. It is not shown again.")}</p></Notice>
    <div className="ps-dl-field">
      <label htmlFor={`${field}-token`}>{t("Token")}</label>
      <div className="ps-dl-copy">
        <input ref={token} id={`${field}-token`} type="text" readOnly value={grant.token} autoComplete="off" spellCheck={false}/>
        <button type="button" className="rc-button" onClick={() => void copy()}>{t("Copy")}</button>
      </div>
      <p className="ps-dl-help" role="status">{copied === "yes" ? t("Token copied.") : copied === "no" ? t("Could not copy. Select the token and copy it by hand.") : ""}</p>
    </div>
    <p className="ps-dl-help">{t("Send the browser link to the recipient and share the token separately. The direct URL requires authentication.")}</p>
    <div className="ps-dl-field">
      <label htmlFor={`${field}-terms`}>{t("Browser link")}</label>
      <input id={`${field}-terms`} type="text" readOnly value={grant.terms_url} onFocus={event => event.currentTarget.select()}/>
    </div>
    <div className="ps-dl-field">
      <label htmlFor={`${field}-download`}>{t("Direct download URL")}</label>
      <input id={`${field}-download`} type="text" readOnly value={grant.download_url} onFocus={event => event.currentTarget.select()}/>
    </div>
    <p className="ps-dl-help">{t("Expires {date}", {date: formatDownloadDate(grant.expires_at, locale)})}</p>
    <div className="ps-dl-box-actions">
      <button type="button" className="rc-button rc-button-primary" onClick={onDone}>{t("Done")}</button>
    </div>
  </section>;
}
