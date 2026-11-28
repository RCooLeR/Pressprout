import {useCallback, useEffect, useRef, useState} from "react";
import type {FormEvent} from "react";
import {api, APIError, errorText} from "./api";
import type {Session} from "./api";
import {useMessages} from "./desk-language";
import {UserFields} from "./site-options";

const messages = {
  "Leave this grant without saving your changes?":"Залишити ці права доступу без збереження змін?",
  "Leave this account without saving your changes?":"Залишити цей обліковий запис без збереження змін?",
  "Your access to manage users changed. Sign in again.":"Ваш доступ до керування користувачами змінився. Увійдіть знову.",
} as const;

interface Grant {role:string; locale?:string; content_id?:string;}
interface User extends Grant {user_id:string; username:string; version:number;}
interface Role {id:string; label:string;}
interface Page<T> {items:T[]; next?:string;}
interface Change {version:number; actor_id:string; changed_at:string; before:Grant; after:Grant;}

const builtins:Role[] = [
  {id:"admin", label:"Administrator"},
  {id:"editor", label:"Editor"},
  {id:"publisher", label:"Publisher"},
  {id:"translator", label:"Translator"},
];
const articleID = /^[\da-f]{8}(?:-[\da-f]{4}){3}-[\da-f]{12}$/i;
const listUsers = (prefix:string, after:string, limit:number, signal:AbortSignal) => {
  const query = new URLSearchParams({limit:String(limit)});
  if (prefix) query.set("prefix",prefix);
  if (after) query.set("after",after);
  return api<Page<User>>("/users?" + query,"GET",undefined,undefined,signal);
};

export function Users({session, onDirty, onBusy, close}:{
  session:Session; onDirty:(dirty:boolean)=>void; onBusy:(busy:boolean)=>void; close:(message:string)=>void;
}) {
  const t = useMessages(messages);
  const [prefix,setPrefix] = useState("");
  const [appliedPrefix,setAppliedPrefix] = useState("");
  const [items,setItems] = useState<User[]>([]);
  const [next,setNext] = useState("");
  const [roles,setRoles] = useState<Role[]>([]);
  const [roleCursor,setRoleCursor] = useState("");
  const [selected,setSelected] = useState<User>();
  const [grant,setGrant] = useState<Grant>();
  const [listBusy,setListBusy] = useState(true);
  const [rolesBusy,setRolesBusy] = useState(true);
  const [busy,setBusy] = useState(false);
  const [fieldsBusy,setFieldsBusy] = useState(false);
  const [fieldsDirty,setFieldsDirty] = useState(false);
  const [conflict,setConflict] = useState(false);
  const [listProblem,setListProblem] = useState("");
  const [rolesProblem,setRolesProblem] = useState("");
  const [problem,setProblem] = useState("");
  const [message,setMessage] = useState("");
  const listRead = useRef<AbortController>(undefined);
  const roleRead = useRef<AbortController>(undefined);
  const write = useRef<AbortController>(undefined);
  const grantHeading = useRef<HTMLHeadingElement>(null);
  const dirty = !!selected && !!grant && (selected.role !== grant.role || (selected.locale ?? "") !== (grant.locale ?? "") ||
    (selected.content_id ?? "") !== (grant.content_id ?? ""));
  const locked = busy || fieldsBusy;
  const deny = useCallback((error:unknown) => {
    if (error instanceof APIError && [401,403].includes(error.status)) {
      close(t("Your access to manage users changed. Sign in again."));
      return true;
    }
    return false;
  },[close,t]);

  const loadUsers = async (search:string, after = "") => {
    listRead.current?.abort();
    const request = new AbortController();
    listRead.current = request;
    setListBusy(true);
    setListProblem("");
    if (!after) {setItems([]);setNext("");}
    try {
      const page = await listUsers(search, after, 25, request.signal);
      if (request.signal.aborted) return;
      setItems(previous => after ? [...previous, ...page.items.filter(user=>!previous.some(row=>row.user_id===user.user_id))] : page.items);
      setNext(page.next ?? "");
    } catch (error) {
      if (!request.signal.aborted && !deny(error)) setListProblem(errorText(error));
    } finally {
      if (!request.signal.aborted) setListBusy(false);
    }
  };

  const loadRoles = async (after = "") => {
    roleRead.current?.abort();
    const request = new AbortController();
    roleRead.current = request;
    setRolesBusy(true);
    setRolesProblem("");
    const query = new URLSearchParams({limit:"25"});
    if (after) query.set("after",after);
    try {
      const page = await api<Page<Role>>("/users/roles?" + query,"GET",undefined,undefined,request.signal);
      if (request.signal.aborted) return;
      setRoles(previous => after ? [...previous, ...page.items.filter(role=>!previous.some(item=>item.id===role.id))] : page.items);
      setRoleCursor(page.next ?? "");
    } catch (error) {
      if (!request.signal.aborted && !deny(error)) setRolesProblem(errorText(error));
    } finally {
      if (!request.signal.aborted) setRolesBusy(false);
    }
  };

  useEffect(() => {
    void loadUsers("");
    void loadRoles();
    return () => {listRead.current?.abort();roleRead.current?.abort();write.current?.abort();};
  }, []);
  useEffect(() => {onDirty(dirty || fieldsDirty);return () => onDirty(false);},[dirty,fieldsDirty,onDirty]);
  useEffect(() => {onBusy(locked);return () => onBusy(false);},[locked,onBusy]);
  useEffect(() => { grantHeading.current?.focus(); }, [selected?.user_id]);

  const edit = (user:User) => {
    setSelected(user);
    setGrant({role:user.role, locale:user.locale ?? "", content_id:user.content_id ?? ""});
    setConflict(false);
    setProblem("");
    setMessage("");
  };
  const select = (user:User) => {
    if (locked) return;
    if (selected?.user_id === user.user_id) {
      grantHeading.current?.focus();
      return;
    }
    if ((dirty || fieldsDirty) && !window.confirm(t(fieldsDirty ?
        "Leave this account without saving your changes?" : "Leave this grant without saving your changes?"))) return;
    edit(user);
  };
  const replace = (user:User) => {
    setItems(previous => previous.map(row=>row.user_id===user.user_id ? user : row));
    edit(user);
  };
  const update = async (event?:FormEvent) => {
    event?.preventDefault();
    if (!selected || !grant || listBusy || locked || write.current || (event && (!dirty || conflict))) return;
    const locale = grant.locale?.trim();
    const content = grant.content_id?.trim();
    if (event && (grant.role === "translator" && !locale || content && (!articleID.test(content) || content === "00000000-0000-0000-0000-000000000000"))) {
      setProblem(grant.role === "translator" && !locale ? "Enter a locale for the translator grant." : "Enter a valid article UUID or leave the article ID blank.");
      return;
    }
    const request = new AbortController();
    write.current = request;
    setBusy(true);
    setProblem("");
    setMessage("");
    try {
      if (!event) {
        const page = await listUsers(selected.username,"",1,request.signal);
        if (request.signal.aborted) return;
        const current = page.items.find(user=>user.user_id===selected.user_id);
        if (!current) throw new Error("This account is no longer in the site user list.");
        replace(current);
        setMessage("Current grant loaded. Review it before making changes.");
        return;
      }
      const updated = await api<User>("/users/" + selected.user_id + "/grant", "PUT",
        {role:grant.role, locale:locale || undefined, content_id:content || undefined}, selected.version, request.signal);
      if (request.signal.aborted) return;
      if (updated.user_id !== selected.user_id) throw new Error("The server returned a grant for another account. Reload this grant before editing again.");
      replace(updated);
      if (updated.user_id === session.user_id) close("Your grant was saved. Sign in again with your updated access.");
      else setMessage("Grant saved.");
    } catch (error) {
      if (request.signal.aborted || deny(error)) return;
      if (event && error instanceof APIError && error.status === 412) {
        setConflict(true);
        setProblem("This grant changed since you opened it. Reload the current grant and review it before saving.");
      } else if (event && error instanceof APIError && error.status === 409) {
        setProblem("The site must keep a site-wide operator. Assign that access to another account first.");
      } else setProblem(errorText(error));
    } finally {
      if (!request.signal.aborted) {write.current = undefined;setBusy(false);}
    }
  };

  const choices = [...builtins,...roles];
  if (selected && !choices.some(role=>role.id===selected.role)) choices.push({id:selected.role,label:selected.role});

  return <main className="ps-main ps-types" id="main">
    <div className="ps-page-heading"><h1>Users</h1></div>
    <div className={selected ? "ps-user-workspace has-selection" : "ps-user-workspace"}>
      <section className="ps-panel ps-user-directory" aria-label="Site users">
        <form className="ps-lookup-form" onSubmit={event=>{event.preventDefault();setAppliedPrefix(prefix);void loadUsers(prefix);}}>
          <label>Username prefix<input autoCapitalize="none" maxLength={64} value={prefix} disabled={locked} onChange={event=>setPrefix(event.target.value)} /></label>
          <div className="ps-actions"><button type="submit" disabled={locked}>Search users</button></div>
        </form>
        {listBusy && <p role="status">Loading users…</p>}
        {listProblem && <p role="alert">{listProblem}</p>}
        {!listBusy && !listProblem && !items.length && <p>No users found.</p>}
        {!!items.length && <ul className="ps-record-list">{items.map(user=><li key={user.user_id}>
          <button type="button" aria-current={selected?.user_id===user.user_id ? "true" : undefined} disabled={locked}
            onClick={()=>select(user)}>Manage {user.username}</button> <span>{user.role}</span>
        </li>)}</ul>}
        {next && <button type="button" disabled={listBusy || locked} onClick={()=>void loadUsers(appliedPrefix,next)}>Load more users</button>}
      </section>
      {selected && <div className="ps-user-detail">
        {grant && <form className="ps-panel" aria-label="Edit user grant" onSubmit={event=>void update(event)}>
          <h2 tabIndex={-1} ref={grantHeading}>Grant for {selected.username}</h2>
          {problem && <p role="alert">{problem}</p>}
          {message && <p role="status">{message}</p>}
          {conflict && <button type="button" disabled={locked || listBusy} onClick={()=>void update()}>Reload current grant</button>}
          <fieldset className="ps-grant-fields" disabled={locked || conflict}>
            <label>Role<select aria-label="Role" value={grant.role} onChange={event=>setGrant({...grant,role:event.target.value})}>
              {choices.map(role=><option key={role.id} value={role.id}>{role.label}</option>)}
            </select></label>
            {rolesBusy && <p role="status">Loading custom roles…</p>}
            {rolesProblem && <p role="alert">{rolesProblem} <button type="button" onClick={()=>void loadRoles(roleCursor)}>Retry loading custom roles</button></p>}
            {roleCursor && !rolesProblem && <button type="button" disabled={rolesBusy} onClick={()=>void loadRoles(roleCursor)}>Load more roles</button>}
            <label>{grant.role === "translator" ? "Locale (required for translators)" : "Locale (optional)"}
              <input aria-label="Locale" autoCapitalize="none" required={grant.role==="translator"} value={grant.locale}
                onChange={event=>setGrant({...grant,locale:event.target.value})} /></label>
            <label>Article ID (optional)<input autoCapitalize="none" value={grant.content_id}
              onChange={event=>setGrant({...grant,content_id:event.target.value})} /></label>
            <div className="ps-actions"><button className="ps-primary" type="submit" disabled={!dirty || listBusy}>Save grant</button></div>
          </fieldset>
        </form>}
        <UserFields userID={selected.user_id} username={selected.username} disabled={busy}
          onDirty={setFieldsDirty} onBusy={setFieldsBusy} onDenied={deny}/>
        <GrantHistory key={selected.user_id} user={selected} deny={deny}/>
      </div>}
    </div>
  </main>;
}

function GrantHistory({user,deny}:{user:User; deny:(error:unknown)=>boolean;}) {
  const [opened,setOpened] = useState(false);
  const [changes,setChanges] = useState<Change[]>([]);
  const [next,setNext] = useState("");
  const [pending,setPending] = useState(false);
  const [problem,setProblem] = useState("");
  const read = useRef<AbortController>(undefined);

  const load = async (before = "") => {
    read.current?.abort();
    const request = new AbortController();
    read.current = request;
    setPending(true);
    setProblem("");
    if (!before) {setChanges([]);setNext("");}
    const query = new URLSearchParams({limit:"25"});
    if (before) query.set("before",before);
    try {
      const page = await api<Page<Change>>("/users/" + user.user_id + "/grant-history?" + query,"GET",undefined,undefined,request.signal);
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
  }, [opened,user.version]);

  const display = (grant:Grant) => <>{grant.role} · {grant.locale || "All locales"} · {grant.content_id || "All articles"}</>;
  return <details className="ps-panel" onToggle={event=>setOpened(event.currentTarget.open)}><summary>Grant history</summary>
    {opened && <div>
      {pending && <p role="status">Loading grant history…</p>}
      {problem && <p role="alert">{problem} <button type="button" onClick={()=>void load(next)}>Retry loading history</button></p>}
      {!pending && !problem && !changes.length && <p>No grant changes recorded.</p>}
      {!!changes.length && <ol>{changes.map(change=><li key={String(change.version)}>
        <time dateTime={change.changed_at}>{new Date(change.changed_at).toLocaleString()}</time> · Operator <code>{change.actor_id}</code>
        <div>From {display(change.before)}</div>
        <div>To {display(change.after)}</div>
      </li>)}</ol>}
      {next && !problem && <button type="button" disabled={pending} onClick={()=>void load(next)}>Load more grant history</button>}
    </div>}
  </details>;
}
