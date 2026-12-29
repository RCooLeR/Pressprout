import {useEffect, useMemo, useRef, useState} from "react";
import type {FormEvent} from "react";
import {FormActions, FormTable, FormTableRow, ListTable, Notice, ScreenHeader} from "@rcooler/react-admin";
import {APIError, errorText, gardenHasCapability} from "../../api";
import type {ContentType, GardenSummary, Session, SiteUserGrant} from "../../api";
import {useMessages} from "../../desk-language";
import {useAdminPatternLabels} from "../../desk/admin-pattern-labels";
import {deskHref, navigate} from "../../desk/router";
import {accessLost, getGardenUser, listGardenAssignableRoles, listGardenUsers, listGrantTypes, setGardenUserGrants} from "./api";
import type {GardenAssignableRoles, GardenManagedUser} from "./api";
import {CheckAccessPanel} from "./check-access";
import {MultiGrantEditor} from "./grant-fields";
import {grantsPreserveExisting, normalizeSiteGrants, sameSiteGrants, siteGrantProblem} from "./roles-model";
import type {SiteGrantProblem} from "./roles-model";
import {useRoleLabel} from "./use-roles";
import {usersMessages} from "./users-messages";

// Garden users: lets a Garden Admin manage existing accounts' grants inside their
// assigned garden(s) and child gardens via /api/v1/gardens/{id}/users*, without
// seeing or disturbing grants outside the garden.
export function GardenUsersScreen({selectedUserID, session, activeGarden, onDirty, onBusy, close}: {
  selectedUserID: string;
  session: Session;
  activeGarden?: GardenSummary;
  onDirty: (dirty: boolean) => void;
  onBusy: (busy: boolean) => void;
  close: (message?: string) => void;
}) {
  const t = useMessages(usersMessages);
  const managedGardens = useMemo(
    () => (session.gardens ?? []).filter(g => gardenHasCapability(g, "users")),
    [session.gardens],
  );
  const initialGardenID = useMemo(() => {
    if (activeGarden && gardenHasCapability(activeGarden, "users")) return activeGarden.garden_id;
    return managedGardens[0]?.garden_id ?? "";
  }, [activeGarden, managedGardens]);
  const [gardenID, setGardenID] = useState(initialGardenID);
  useEffect(() => {
    if (activeGarden && gardenHasCapability(activeGarden, "users")) {
      setGardenID(activeGarden.garden_id);
    } else if (!managedGardens.some(g => g.garden_id === gardenID)) {
      setGardenID(managedGardens[0]?.garden_id ?? "");
    }
  }, [activeGarden, managedGardens, gardenID]);

  const selectedGarden = managedGardens.find(g => g.garden_id === gardenID) ?? managedGardens[0];
  const subtreeGardens = useMemo(() => {
    if (!selectedGarden) return [];
    return (session.gardens ?? []).filter(
      g => g.garden_id === selectedGarden.garden_id || g.parent_garden_id === selectedGarden.garden_id,
    );
  }, [selectedGarden, session.gardens]);

  if (!selectedGarden) {
    return <main className="ps-main ps-users" id="main">
      <ScreenHeader title={t("Garden users")}>
        <Notice tone="info"><p>{t("No gardens are assigned for user management.")}</p></Notice>
      </ScreenHeader>
    </main>;
  }

  if (selectedUserID) {
    return <GardenUserEditor
      key={`${selectedGarden.garden_id}:${selectedUserID}`}
      garden={selectedGarden}
      subtreeGardens={subtreeGardens}
      userID={selectedUserID}
      session={session}
      onDirty={onDirty}
      onBusy={onBusy}
      close={close}
    />;
  }

  return <GardenUsersList
    key={selectedGarden.garden_id}
    garden={selectedGarden}
    managedGardens={managedGardens}
    onSelectGarden={setGardenID}
    session={session}
    onBusy={onBusy}
    close={close}
  />;
}

function GardenUsersList({garden, managedGardens, onSelectGarden, session, onBusy, close}: {
  garden: GardenSummary;
  managedGardens: readonly GardenSummary[];
  onSelectGarden: (id: string) => void;
  session: Session;
  onBusy: (busy: boolean) => void;
  close: (message?: string) => void;
}) {
  const t = useMessages(usersMessages);
  const labels = useAdminPatternLabels();
  const [search, setSearch] = useState("");
  const [appliedSearch, setAppliedSearch] = useState("");
  const [hasAccessOnly, setHasAccessOnly] = useState(false);
  const [items, setItems] = useState<GardenManagedUser[]>([]);
  const [nextCursor, setNextCursor] = useState<string>();
  const [loading, setLoading] = useState(true);
  const [loadingMore, setLoadingMore] = useState(false);
  const [problem, setProblem] = useState("");
  const [attempt, setAttempt] = useState(0);
  const [roles, setRoles] = useState<GardenAssignableRoles>({built_in: [], custom: []});
  const roleLabel = useRoleLabel(roles.custom);

  const deny = (error: unknown) => {
    if (!accessLost(error)) return false;
    close(t("Your access to manage users changed. Sign in again."));
    return true;
  };

  useEffect(() => { onBusy(loadingMore); return () => onBusy(false); }, [loadingMore, onBusy]);

  useEffect(() => {
    const controller = new AbortController();
    listGardenAssignableRoles(garden.garden_id, controller.signal)
      .then(result => { if (!controller.signal.aborted) setRoles(result); })
      .catch(() => {});
    return () => controller.abort();
  }, [garden.garden_id]);

  useEffect(() => {
    const controller = new AbortController();
    setLoading(true);
    setProblem("");
    listGardenUsers(garden.garden_id, {
      search: appliedSearch || undefined,
      has_access: hasAccessOnly ? "true" : undefined,
      limit: 50,
    }, controller.signal).then(page => {
      if (controller.signal.aborted) return;
      setItems(page.items ?? []);
      setNextCursor(page.next);
    }).catch(error => {
      if (!controller.signal.aborted && !deny(error)) setProblem(errorText(error));
    }).finally(() => {
      if (!controller.signal.aborted) setLoading(false);
    });
    return () => controller.abort();
  }, [garden.garden_id, appliedSearch, hasAccessOnly, attempt]);

  const loadMore = async () => {
    if (!nextCursor || loadingMore) return;
    setLoadingMore(true);
    try {
      const page = await listGardenUsers(garden.garden_id, {
        search: appliedSearch || undefined,
        has_access: hasAccessOnly ? "true" : undefined,
        after: nextCursor,
        limit: 50,
      });
      setItems(prev => [...prev, ...(page.items ?? [])]);
      setNextCursor(page.next);
    } catch (error) {
      if (!deny(error)) setProblem(errorText(error));
    } finally {
      setLoadingMore(false);
    }
  };

  const describeGrants = (user: GardenManagedUser) => {
    const parts: string[] = [];
    if (user.grants.length > 0) {
      const first = roleLabel(user.grants[0].role);
      parts.push(user.grants.length > 1 ? t("{role} (+{count} more)", {role: first, count: String(user.grants.length - 1)}) : first);
    } else {
      parts.push(t("No grants"));
    }
    if (user.has_other_access) parts.push(t("Other gardens"));
    return parts.join(" · ");
  };

  return <main className="ps-main ps-users" id="main">
    <ScreenHeader title={t("Garden users")}>
      <p className="ps-users-lead">{t("Manage who has access to {garden} and its child gardens. Grants outside this garden are preserved untouched.", {garden: garden.name})}</p>
      {problem && <Notice tone="error">
        <p>{t("Could not load users.")} <span lang="en">{problem}</span></p>
        <button type="button" className="rc-button" onClick={() => setAttempt(v => v + 1)}>{t("Retry")}</button>
      </Notice>}
    </ScreenHeader>
    <div style={{display: "flex", flexWrap: "wrap", gap: "0.75rem", alignItems: "center", marginBottom: "1rem"}}>
      {managedGardens.length > 1 && <label style={{display: "flex", alignItems: "center", gap: "0.5rem"}}>
        <span>{t("Managed garden")}</span>
        <select className="form-select" style={{width: "auto"}} value={garden.garden_id}
          onChange={event => onSelectGarden(event.target.value)}>
          {managedGardens.map(g => <option key={g.garden_id} value={g.garden_id}>{g.name}</option>)}
        </select>
      </label>}
      <form style={{display: "flex", gap: "0.5rem", alignItems: "center"}} onSubmit={event => {
        event.preventDefault();
        setAppliedSearch(search.trim());
      }}>
        <input type="search" className="form-control ps-users-short" value={search}
          placeholder={t("Search users")} aria-label={t("Search users")}
          onChange={event => setSearch(event.target.value)}/>
        <button type="submit" className="rc-button">{t("Search users")}</button>
      </form>
      <label className="form-check" style={{marginBottom: 0}}>
        <input className="form-check-input" type="checkbox" checked={hasAccessOnly}
          onChange={event => setHasAccessOnly(event.target.checked)}/>{" "}
        {t("Only users with access in this garden")}
      </label>
    </div>
    <ListTable
      label={t("Garden users")}
      rows={items}
      rowKey={user => user.user_id}
      rowLabel={user => user.username}
      loading={loading}
      empty={<p className="ps-muted">{t(appliedSearch ? "No users match this search." : "No users found.")}</p>}
      labels={{...labels.listTable, loading: t("Loading users…")}}
      columns={[
        {key: "username", header: t("Username"), render: user => <>
          <a href={deskHref(`users/garden/${encodeURIComponent(user.user_id)}`)}
            onClick={event => { event.preventDefault(); navigate(deskHref(`users/garden/${encodeURIComponent(user.user_id)}`)); }}>
            <strong><bdi>{user.username}</bdi></strong>
          </a>
          {user.display_name && <span className="ps-muted"> · <bdi>{user.display_name}</bdi></span>}
          {user.user_id === session.user_id && <span className="ps-users-tag">{t("you")}</span>}
        </>},
        {key: "grants", header: t("Access grants"), render: user => describeGrants(user)},
        {key: "actions", header: t("Actions"), render: user => (
          <a className="rc-button" href={deskHref(`users/garden/${encodeURIComponent(user.user_id)}`)}
            onClick={event => { event.preventDefault(); navigate(deskHref(`users/garden/${encodeURIComponent(user.user_id)}`)); }}>
            {t("Edit")}
          </a>
        )},
      ]}
    />
    {nextCursor && <p style={{marginTop: "0.75rem"}}>
      <button type="button" className="rc-button" disabled={loadingMore} onClick={() => void loadMore()}>
        {t("Load more users")}
      </button>
    </p>}
  </main>;
}

type EditOutcome = "" | "saved" | "reloaded" | "conflict" | "invalid";

function GardenUserEditor({garden, subtreeGardens, userID, session, onDirty, onBusy, close}: {
  garden: GardenSummary;
  subtreeGardens: readonly GardenSummary[];
  userID: string;
  session: Session;
  onDirty: (dirty: boolean) => void;
  onBusy: (busy: boolean) => void;
  close: (message?: string) => void;
}) {
  const t = useMessages(usersMessages);
  const [user, setUser] = useState<GardenManagedUser>();
  const [grants, setGrants] = useState<SiteUserGrant[]>([]);
  const [roles, setRoles] = useState<GardenAssignableRoles>({built_in: [], custom: []});
  const [types, setTypes] = useState<ContentType[]>([]);
  const [readProblem, setReadProblem] = useState("");
  const [missing, setMissing] = useState(false);
  const [saving, setSaving] = useState(false);
  const [problems, setProblems] = useState<SiteGrantProblem[]>([]);
  const [outcome, setOutcome] = useState<EditOutcome>("");
  const [savedPreserved, setSavedPreserved] = useState(false);
  const [forceRevoke, setForceRevoke] = useState(false);
  const [failure, setFailure] = useState("");
  const heading = useRef<HTMLHeadingElement>(null);

  const deny = (error: unknown) => {
    if (!accessLost(error)) return false;
    close(t("Your access to manage users changed. Sign in again."));
    return true;
  };

  const self = user?.user_id === session.user_id;
  const baseline = user?.grants ?? [];
  const dirty = !!user && !sameSiteGrants(baseline, grants);
  const wideningOnly = dirty && grantsPreserveExisting(grants, baseline);
  const locked = saving || self;
  const timeZone = session.site_dates?.time_zone;

  const adopt = (account: GardenManagedUser) => {
    setUser(account);
    setGrants(account.grants ?? []);
    setProblems([]);
    setForceRevoke(false);
  };

  useEffect(() => {
    const controller = new AbortController();
    Promise.all([
      getGardenUser(garden.garden_id, userID, controller.signal),
      listGardenAssignableRoles(garden.garden_id, controller.signal),
    ]).then(([account, assignable]) => {
      if (controller.signal.aborted) return;
      adopt(account);
      setRoles(assignable);
    }).catch(error => {
      if (controller.signal.aborted || deny(error)) return;
      if (error instanceof APIError && (error.status === 404 || error.status === 400)) setMissing(true);
      else setReadProblem(errorText(error));
    });
    listGrantTypes(controller.signal).then(items => { if (!controller.signal.aborted) setTypes(items); }).catch(() => {});
    return () => controller.abort();
  }, [garden.garden_id, userID]);

  useEffect(() => { onDirty(dirty); return () => onDirty(false); }, [dirty, onDirty]);
  useEffect(() => { onBusy(saving); return () => onBusy(false); }, [saving, onBusy]);
  useEffect(() => { if (outcome === "saved" || outcome === "reloaded") heading.current?.focus(); }, [outcome]);

  const reload = async () => {
    if (!user || saving) return;
    setSaving(true);
    setFailure("");
    try {
      adopt(await getGardenUser(garden.garden_id, user.user_id));
      setOutcome("reloaded");
    } catch (error) {
      if (!deny(error)) setFailure(errorText(error));
    } finally {
      setSaving(false);
    }
  };

  const save = async (event: FormEvent) => {
    event.preventDefault();
    if (!user || locked || !dirty || outcome === "conflict") return;
    const normalized = normalizeSiteGrants(grants.map(g => ({
      ...g,
      all_gardens: false,
      gardens: g.gardens?.length ? g.gardens : [garden.garden_id],
    })));
    const found = normalized.map(siteGrantProblem);
    setProblems(found);
    if (found.some(Boolean)) return;
    setSaving(true);
    setOutcome("");
    setFailure("");
    try {
      const saved = await setGardenUserGrants(garden.garden_id, user, normalized, forceRevoke);
      const revoked = saved.credentials_revoked !== false;
      adopt({
        ...user,
        ...saved,
        ...(revoked ? {active_sessions: 0, active_personal_keys: 0, active_agent_connections: 0} : {}),
      });
      setSavedPreserved(!revoked);
      setOutcome("saved");
    } catch (error) {
      if (deny(error)) return;
      if (error instanceof APIError && error.status === 412) setOutcome("conflict");
      else if (error instanceof APIError && error.status === 422) setOutcome("invalid");
      else setFailure(errorText(error));
    } finally {
      setSaving(false);
    }
  };

  if (missing) {
    return <main className="ps-main ps-users" id="main">
      <ScreenHeader title={t("Edit user")}>
        <Notice tone="error"><p>{t("This account does not exist on this site.")}</p>
          <a href={deskHref("users/garden")}>{t("Back to garden users")}</a></Notice>
      </ScreenHeader>
    </main>;
  }

  return <main className="ps-main ps-users ps-users-edit" id="main">
    <ScreenHeader title={user ? t("Edit user {username}", {username: user.username}) : t("Edit user")}>
      <p><a href={deskHref("users/garden")}>{t("Back to garden users")}</a> · <strong><bdi>{garden.name}</bdi></strong></p>
      {self && <Notice tone="info"><p>{t("You cannot change your own garden grants here.")}</p></Notice>}
      {readProblem && <Notice tone="error"><p>{t("Could not load this account.")} <span lang="en">{readProblem}</span></p></Notice>}
    </ScreenHeader>
    {!user && !readProblem && <p role="status">{t("Loading the account…")}</p>}
    {user && <>
      <form className="ps-users-grant" aria-labelledby="ps-garden-user-grant-heading" onSubmit={event => void save(event)} noValidate>
        <h2 id="ps-garden-user-grant-heading" tabIndex={-1} ref={heading}>{t("Access grants")}</h2>
        {user.has_other_access && <Notice tone="info" inline>
          <p>{t("This person also has access outside this garden, which will not be changed.")}</p>
        </Notice>}
        {outcome === "saved" && <Notice tone="success" inline><p>{t(savedPreserved
          ? "Access saved. Active sessions, personal keys, and AI connections stayed active."
          : "Access saved. Active sessions, personal keys, and AI connections were revoked.")}</p></Notice>}
        {outcome === "reloaded" && <Notice tone="info" inline><p>{t("Current grant loaded. Review it before making changes.")}</p></Notice>}
        {outcome === "conflict" && <Notice tone="error" inline>
          <p>{t("This grant changed since you opened it. Reload the current grant and review it before saving.")}</p>
          <button type="button" className="rc-button" disabled={saving} onClick={() => void reload()}>{t("Reload current grant")}</button>
        </Notice>}
        {outcome === "invalid" && <Notice tone="error" inline><p>{t("Use a role of this site and a language or article it has.")}</p></Notice>}
        {failure && <Notice tone="error" inline><p>{t("Could not save the grant.")} <span lang="en">{failure}</span></p></Notice>}
        <FormTable>
          {user.display_name && <FormTableRow label={t("Staff display name")}>
            {() => <bdi>{user.display_name}</bdi>}
          </FormTableRow>}
          <FormTableRow label={t("Username")}>
            {control => <input {...control} className="form-control ps-users-short" value={user.username} readOnly/>}
          </FormTableRow>
        </FormTable>
        <MultiGrantEditor
          grants={grants}
          onChange={next => { setGrants(next); setProblems([]); }}
          roles={roles.custom}
          allowedBuiltInRoles={roles.built_in}
          gardens={subtreeGardens}
          defaultGardenID={garden.garden_id}
          types={types}
          timeZone={timeZone}
          disabled={locked || outcome === "conflict"}
          problems={problems}
        />
        {!self && (() => {
          const sessions = user.active_sessions ?? 0;
          const personalKeys = user.active_personal_keys ?? 0;
          const agents = user.active_agent_connections ?? 0;
          const hasCounts = user.active_sessions !== undefined || user.active_personal_keys !== undefined || user.active_agent_connections !== undefined;
          const willRevoke = !wideningOnly || forceRevoke;
          return <Notice tone={willRevoke ? "warning" : "info"} inline>
            <p>{willRevoke
              ? (hasCounts
                ? t("Removing or narrowing access revokes credentials immediately: {sessions} active session(s), {keys} personal key(s), {agents} AI connection(s).",
                  {sessions: String(sessions), keys: String(personalKeys), agents: String(agents)})
                : t("Saving access changes signs this person out immediately and revokes their personal keys and AI connections."))
              : (hasCounts
                ? t("Adding or widening access keeps existing credentials active ({sessions} active session(s), {keys} personal key(s), {agents} AI connection(s)).",
                  {sessions: String(sessions), keys: String(personalKeys), agents: String(agents)})
                : t("Adding or widening access keeps existing sessions, personal keys, and AI connections active."))}</p>
            {wideningOnly && <label className="form-check" style={{marginTop: "0.35rem"}}>
              <input className="form-check-input" type="checkbox" checked={forceRevoke} disabled={saving}
                onChange={event => setForceRevoke(event.target.checked)}/>{" "}
              {t("Also sign out and revoke existing keys and AI connections")}
            </label>}
          </Notice>;
        })()}
        <FormActions>
          <button type="submit" className="ps-primary btn btn-primary" disabled={!dirty || locked || outcome === "conflict"}>{t("Save access")}</button>
        </FormActions>
      </form>
      <CheckAccessPanel key={`garden-check-${user.user_id}-${user.version}`} userID={user.user_id} username={user.username} deny={deny}/>
    </>}
  </main>;
}
