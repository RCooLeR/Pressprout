import {useEffect, useState} from "react";
import {useMessages} from "../../../desk-language";
import {listUsers} from "../../users/api";
import type {ManagedUser} from "../../users/api";
import {usersMessages} from "../../users/users-messages";
import {libraryMessages} from "./library-messages";

function staffLabel(user: ManagedUser) {
  return user.display_name ? `${user.display_name} (${user.username})` : user.username;
}

export function TransferOwner({count, busy, cancel, transfer}: {
  count: number; busy: boolean; cancel: () => void; transfer: (ownerID: string) => void;
}) {
  const t = useMessages(libraryMessages);
  const users = useMessages(usersMessages);
  const [search, setSearch] = useState("");
  const [page, setPage] = useState({q: "", after: ""});
  const [accounts, setAccounts] = useState<ManagedUser[]>([]);
  const [next, setNext] = useState("");
  const [owner, setOwner] = useState("");
  const [loading, setLoading] = useState(true);
  const [failed, setFailed] = useState(false);
  useEffect(() => {
    const request = new AbortController();
    setLoading(true);
    setFailed(false);
    setOwner("");
    listUsers({...page, limit: 50}, request.signal).then(result => {
      if (request.signal.aborted) return;
      setAccounts(previous => page.after ? [...previous, ...result.items] : result.items);
      setNext(result.next ?? "");
    }).catch(() => {
      if (!request.signal.aborted) setFailed(true);
    }).finally(() => {
      if (!request.signal.aborted) setLoading(false);
    });
    return () => request.abort();
  }, [page]);
  const recipient = accounts.find(user => user.user_id === owner);
  return <fieldset disabled={busy || loading} className="ps-panel">
    <legend>{t("Transfer ownership")}</legend>
    <form onSubmit={event => { event.preventDefault(); setPage({q: search.trim(), after: ""}); }}>
      <label>{users("Search users")}
        <input type="search" maxLength={128} className="rc-input" value={search} onChange={event => {
          setOwner("");
          setSearch(event.target.value);
        }}/>
      </label>
      <button type="submit" className="rc-button">{t("Search")}</button>
    </form>
    {failed ? <p role="alert">{users("Could not load users.")}</p> : !loading && search.trim() === page.q && <>
      {accounts.length === 0 ? <p>{users("No users match this search.")}</p> :
        <label>{t("New owner")}
          <select className="rc-input" value={owner} onChange={event => setOwner(event.target.value)}>
            <option value="">—</option>
            {accounts.map(user => <option key={user.user_id} value={user.user_id}>{staffLabel(user)}</option>)}
          </select>
        </label>}
      {next && <button type="button" className="rc-button" onClick={() => setPage({...page, after: next})}>{t("Show more users")}</button>}
      {recipient && <button type="button" className="ps-primary btn btn-primary" onClick={() => transfer(recipient.user_id)}>
        {t("Transfer {count} selected to {owner}", {count, owner: staffLabel(recipient)})}
      </button>}
    </>}
    <button type="button" className="rc-button" onClick={cancel}>{t("Cancel")}</button>
  </fieldset>;
}
