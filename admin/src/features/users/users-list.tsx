import {useEffect, useRef, useState} from "react";
import {ListTable, Notice, ScreenHeader, ScreenOptions, useListSelection} from "@rcooler/react-admin";
import type {ListColumn, ListView} from "@rcooler/react-admin";
import {APIError, readsDrafts, errorText} from "../../api";
import type {Session} from "../../api";
import {useDeskLanguage, useMessages} from "../../desk-language";
import {deskPlural} from "../../desk-language-packs";
import {useAdminPatternLabels} from "../../desk/admin-pattern-labels";
import {deskHref, navigate} from "../../desk/router";
import type {DeskLocation} from "../../desk/router";
import {accessLost, countUsers, listUsers, saveGrant} from "./api";
import type {ManagedUser, RoleCounts} from "./api";
import {bulkGrant, roleOrder, sameGrant} from "./roles-model";
import {StatusBadge} from "./ui/status-badge";
import {useCustomRoles, useRoleLabel} from "./use-roles";
import {accountsChanged, usersMessages} from "./users-messages";

const perPageKey = "pressprout-users-per-page";
const columnsKey = "pressprout-users-hidden-columns";
const optionalColumns = ["role", "language", "article", "sign-in"] as const;

function storedPerPage() {
  try {
    const value = Number(localStorage.getItem(perPageKey));
    return Number.isInteger(value) && value >= 1 && value <= 100 ? value : 20;
  } catch { return 20; }
}
function storedHidden(): Set<string> {
  try {
    const value: unknown = JSON.parse(localStorage.getItem(columnsKey) ?? "[]");
    return new Set(Array.isArray(value) ? value.filter((key): key is string => typeof key === "string") : []);
  } catch { return new Set(); }
}

interface BulkResult {role: string; changed: number; skippedSelf: boolean; needsLanguage: string[]; kept: string[]; stale: string[]; failed: string;}

// All users: role views with counts, a staff directory search, a bulk role change and row actions, in
// the WordPress users list layout. The API pages accounts by username, so the list keeps the
// cursor of every page it has seen.
export function UsersList({session, location, onBusy, close}: {
  session: Session; location: DeskLocation; onBusy: (busy: boolean) => void; close: (message?: string) => void;
}) {
  const t = useMessages(usersMessages);
  const {locale} = useDeskLanguage();
  const labels = useAdminPatternLabels();
  const role = location.query.get("role") ?? "";
  const search = location.query.get("s") ?? "";
  const invalidSearch = Array.from(search).length > 128 || /\p{Cc}/u.test(search);
  const [draft, setDraft] = useState(search);
  const [perPage, setPerPage] = useState(storedPerPage);
  const [hidden, setHidden] = useState(storedHidden);
  const [items, setItems] = useState<ManagedUser[]>([]);
  const [cursors, setCursors] = useState<string[]>([""]);
  const [page, setPage] = useState(1);
  const [next, setNext] = useState("");
  const [pending, setPending] = useState(true);
  const [problem, setProblem] = useState("");
  const [counts, setCounts] = useState<RoleCounts>();
  const [bulk, setBulk] = useState<BulkResult>();
  const [applying, setApplying] = useState(false);
  const [revision, setRevision] = useState(0);
  const read = useRef<AbortController | null>(null);
  const deny = (error: unknown) => {
    if (!accessLost(error)) return false;
    close(t("Your access to manage users changed. Sign in again."));
    return true;
  };
  const custom = useCustomRoles(deny);
  const roleLabel = useRoleLabel(custom.roles);
  const selection = useListSelection(items.map(user => user.user_id));

  const load = async (target: number, known: string[]) => {
    read.current?.abort();
    if (invalidSearch) {
      setPending(false);
      setProblem("");
      setItems([]);
      setNext("");
      return;
    }
    const request = new AbortController();
    read.current = request;
    setPending(true);
    setProblem("");
    try {
      const result = await listUsers({q: search, role, after: known[target - 1] ?? "", limit: perPage}, request.signal);
      if (request.signal.aborted) return;
      setItems(result.items);
      setNext(result.next ?? "");
      setPage(target);
      if (result.next) setCursors(previous => [...previous.slice(0, target), result.next as string]);
    } catch (error) {
      if (!request.signal.aborted && !deny(error)) setProblem(errorText(error));
    } finally {
      if (!request.signal.aborted) setPending(false);
    }
  };
  useEffect(() => {
    setDraft(search);
    setCursors([""]);
    selection.clear();
    void load(1, [""]);
    return () => read.current?.abort();
  }, [role, search, perPage, revision]);
  useEffect(() => {
    const request = new AbortController();
    countUsers(request.signal).then(result => { if (!request.signal.aborted) setCounts(result); })
      .catch(error => { if (!request.signal.aborted) deny(error); });
    return () => request.abort();
  }, [revision]);
  useEffect(() => { onBusy(applying); return () => onBusy(false); }, [applying, onBusy]);

  const changeRoles = async (target: string) => {
    const chosen = items.filter(user => selection.selected.has(user.user_id));
    if (applying || !chosen.length) return;
    setApplying(true);
    setBulk(undefined);
    const result: BulkResult = {role: target, changed: 0, skippedSelf: false, needsLanguage: [], kept: [], stale: [], failed: ""};
    for (const user of chosen) {
      if (user.user_id === session.user_id) { result.skippedSelf = true; continue; }
      const grant = bulkGrant(user, target);
      if (!grant) { result.needsLanguage.push(user.username); continue; }
      if (sameGrant(user, grant)) continue;
      try {
        await saveGrant(user, grant);
        result.changed++;
      } catch (error) {
        if (deny(error)) return;
        if (error instanceof APIError && error.status === 409) result.kept.push(user.username);
        else if (error instanceof APIError && error.status === 412) result.stale.push(user.username);
        else { result.failed = errorText(error); break; }
      }
    }
    setBulk(result);
    setApplying(false);
    setRevision(previous => previous + 1);
  };

  const columns: ListColumn<ManagedUser>[] = [
    {key: "username", header: t("Username"), primary: true, render: user => <>
      <a className="ps-users-name" href={deskHref("users/" + user.user_id)}><strong><bdi>{user.username}</bdi></strong></a>
      {user.display_name && <span> · <bdi>{user.display_name}</bdi></span>}
      {user.user_id === session.user_id && <span className="ps-users-you"> — {t("you")}</span>}
    </>},
    {key: "role", header: t("Role"), render: user => {
      const grants = user.grants;
      if (Array.isArray(grants)) {
        if (grants.length === 0) return <span className="ps-muted">{t("No grants")}</span>;
        if (grants.length === 1) return roleLabel(grants[0].role);
        return t("{role} (+{count} more)", {role: roleLabel(grants[0].role), count: String(grants.length - 1)});
      }
      return user.role ? roleLabel(user.role) : <span className="ps-muted">{t("No grants")}</span>;
    }},
    {key: "language", header: t("Language"), render: user => {
      const grants = user.grants;
      if (Array.isArray(grants)) {
        if (grants.length === 0) return <span className="ps-muted">—</span>;
        if (grants.some(g => g.all_locales)) return t("All languages");
        const locs = [...new Set(grants.flatMap(g => g.locales ?? []))].sort();
        return locs.length ? <bdi>{locs.join(", ")}</bdi> : <span className="ps-muted">—</span>;
      }
      return user.locale ? <bdi>{user.locale}</bdi> : t("All languages");
    }},
    {key: "sign-in", header: t("Sign-in"), render: user => user.authenticator || user.linked_sign_in ? <span className="ps-users-badges">
      {user.authenticator && <StatusBadge on>{t("Authenticator")}</StatusBadge>}
      {user.linked_sign_in && <StatusBadge on>{t("Linked account")}</StatusBadge>}
    </span> : <span className="ps-muted">{t("Password only")}</span>},
  ];
  const held = counts?.roles ?? [];
  const order = roleOrder([...held.map(entry => entry.role), ...(role && !held.some(entry => entry.role === role) ? [role] : [])], custom.roles);
  const views: ListView[] = [
    // As in WordPress, a view starts a new list: it drops the search.
    {key: "all", label: t("All"), count: counts?.total, current: !role, href: deskHref("users")},
    ...order.map(id => ({key: id, label: roleLabel(id), count: held.find(entry => entry.role === id)?.count ?? 0,
      current: role === id, href: deskHref("users", {role: id})})),
  ];
  const bulkRoles = roleOrder(["admin", "editor", "publisher", "translator", "reviewer", "author", "viewer", ...custom.roles.map(entry => entry.id)], custom.roles);
  const numbers = new Intl.NumberFormat(locale);
  const busy = applying || pending;

  return <main className="ps-main ps-users" id="main">
    <ScreenHeader title={t("Users")} action={{label: t("Add user"), href: deskHref("users/new")}}
      meta={<ScreenOptions label={labels.screenOptions} applyLabel={labels.apply}
        columns={{legend: labels.columns, items: optionalColumns.map(key => ({key, label: String(columns.find(column => column.key === key)?.header), checked: !hidden.has(key)})),
          onToggle: (key, checked) => {
            const value = new Set(hidden);
            if (checked) value.delete(key); else value.add(key);
            setHidden(value);
            try { localStorage.setItem(columnsKey, JSON.stringify([...value])); } catch { /* This page keeps the choice. */ }
          }}}
        perPage={{label: labels.perPage, legend: labels.pagination, value: perPage, min: 1, max: 100, onApply: value => {
          setPerPage(value);
          try { localStorage.setItem(perPageKey, String(value)); } catch { /* This page keeps the choice. */ }
        }}}/>}>
      {search && <p className="ps-users-search-note">{t("Search results for “{search}”", {search})}</p>}
      {bulk && <BulkNotice result={bulk} roleLabel={roleLabel} dismiss={() => setBulk(undefined)} dismissLabel={labels.dismiss}/>}
      {custom.problem && <Notice tone="warning">
        <p>{t("Could not load the custom roles.")} <span lang="en">{custom.problem}</span></p>
        <button type="button" className="rc-button" onClick={custom.retry}>{t("Retry")}</button>
      </Notice>}
    </ScreenHeader>
    <ListTable label={t("Users")} rows={items} rowKey={user => user.user_id} rowLabel={user => user.username} columns={columns}
      hiddenColumns={hidden} selection={selection}
      views={{label: t("Filter users by role"), views, formatCount: count => `(${numbers.format(count)})`}}
      search={{label: t("Search users"), buttonLabel: t("Search users"), value: draft, onChange: setDraft, disabled: applying,
        onSubmit: value => navigate(deskHref("users", {role, s: value.trim()}))}}
      bulkActions={{label: labels.bulkActions, applyLabel: labels.apply, disabled: busy || !!problem,
        actions: bulkRoles.map(id => ({value: id, label: t("Change role to {role}", {role: roleLabel(id)})})),
        onApply: value => void changeRoles(value)}}
      rowActions={user => [
        {key: "edit", label: t("Edit"), href: deskHref("users/" + user.user_id), ariaLabel: t("Edit {username}", {username: user.username})},
        ...(readsDrafts(session) ? [
          {key:"articles", label:t("View owned articles"), href:deskHref("articles", {author:user.user_id})},
        ] : []),
        ...(user.user_id === session.user_id ? [{key: "profile", label: t("Profile"), href: deskHref("profile")}] : []),
      ]}
      pagination={{page, hasNext: !!next, disabled: busy, labels: labels.paginationLabels, onPage: target => void load(target, cursors)}}
      loading={pending} labels={{...labels.listTable, loading: t("Loading users…")}}
      empty={search ? t("No users match this search.") : t("No users found.")}
      problem={invalidSearch ? <Notice tone="error" inline>
        {t("Use up to 128 characters without control characters.")}
      </Notice> : problem ? <Notice tone="error" inline>
        <p>{t("Could not load users.")} <span lang="en">{problem}</span></p>
        <button type="button" className="rc-button" onClick={() => setRevision(previous => previous + 1)}>{t("Retry")}</button>
      </Notice> : undefined}/>
  </main>;
}

function BulkNotice({result, roleLabel, dismiss, dismissLabel}: {
  result: BulkResult; roleLabel: (id: string) => string; dismiss: () => void; dismissLabel: string;
}) {
  const t = useMessages(usersMessages);
  const {locale} = useDeskLanguage();
  const problems = result.skippedSelf || result.needsLanguage.length || result.kept.length || result.stale.length || result.failed;
  return <Notice tone={problems ? "warning" : "success"} onDismiss={dismiss} dismissLabel={dismissLabel}>
    <p>{deskPlural(locale, accountsChanged, result.changed, {role: roleLabel(result.role)})}</p>
    {!!problems && <ul className="ps-users-notes">
      {result.skippedSelf && <li>{t("Your own account was left unchanged. Change your role on its Edit screen.")}</li>}
      {!!result.needsLanguage.length && <li>{t("These accounts need a language to become translators: {names}", {names: result.needsLanguage.join(", ")})}</li>}
      {!!result.kept.length && <li>{t("The site must keep a site-wide administrator, so these accounts kept their role: {names}", {names: result.kept.join(", ")})}</li>}
      {!!result.stale.length && <li>{t("These accounts changed since the list loaded. Review them and try again: {names}", {names: result.stale.join(", ")})}</li>}
      {result.failed && <li>{t("The change stopped.")} <span lang="en">{result.failed}</span></li>}
    </ul>}
  </Notice>;
}
