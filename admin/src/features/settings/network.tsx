// Manages directory entries for independently installed sites.
import {useEffect, useRef, useState} from "react";
import {FormActions, FormTable, FormTableRow, Notice, PostBox, ScreenHeader} from "@rcooler/react-admin";
import {api, APIError} from "../../api";
import type {JSONInteger} from "../../api";
import {useDeskLanguage, useMessages} from "../../desk-language";
import {defineMessages} from "../../desk-language-packs";

const messages = defineMessages("features/settings/network", [
  "Network sites",
  "Register an existing site to keep its public and desk addresses in this directory.",
  "Loading network sites…",
  "No sites are registered in this directory.",
  "Register site",
  "Reserve a new site",
  "Save site reservation",
  "Provision key",
  "Use 1 to 48 lowercase letters, digits or hyphens. Start with a letter.",
  "Pending provisioning",
  "Installed, awaiting routing",
  "Deploy routes for both addresses, using the backend map or your external router. Check the public page and Desk sign-in before activating.",
  "Activate {name}",
  "Have you checked both the public page and Desk sign-in for {name}?",
  "Could not activate this site. Refresh sites and check the addresses.",
  "Resume provisioning against the original database. This reservation is already bound.",
  "The reservation changed. Review its updated status.",
  "Ready",
  "A host operator completes setup with this local command and supplies the target database and initial account.",
  "Site reservation saved.",
  "Could not reserve this site.",
  "This key or address is already in use.",
  "Refresh sites",
  "Edit {name}",
  "Cancel reservation for {name}",
  "Unregister {name}",
  "Cancel the reservation for {name} and release its key and addresses?",
  "Remove {name} from the directory? The installation and deployed routes will stay intact.",
  "Directory entry removed.",
  "Could not remove this entry. Refresh sites to check for changes. Reservations cannot be cancelled once provisioning starts.",
  "Edit directory entry",
  "Site ID",
  "Host ID",
  "Display name",
  "Public origin",
  "Desk origin",
  "Use an HTTPS origin or a loopback HTTP origin without a path.",
  "Use the same origin or different hostnames for the public site and desk.",
  "Enter a nonzero UUID.",
  "Enter a name of up to 120 characters.",
  "Open public site",
  "Open desk",
  "Save directory entry",
  "Directory entry saved.",
  "Cancel",
  "Show more sites",
  "Retry",
  "Could not load the network directory.",
  "Could not save this directory entry.",
  "This site ID, host ID or address is already registered.",
  "This site changed elsewhere. Your edits are still here.",
  "Reload saved details",
  "Latest saved details",
  "Keep my edits",
  "Use saved details",
  "Your network access is no longer available.",
  "Discard your unsaved directory edits?",
]);

type Draft = {site_id:string; host_id:string; display_name:string; public_origin:string; desk_origin:string; key?:string};
type Site = Omit<Draft,"key"> & {version:JSONInteger; provision_key?:string; can_cancel?:boolean; provision_state?:"pending" | "installed" | "ready"};
type Page = {items:Site[]; next?:string};
type Editor = {draft:Draft; saved?:Site; mode?:"provision"};
type Notice = keyof typeof messages;
const endpoint = "/network/sites";
const provisions = "/network/provisions";
const empty: Draft = {site_id:"",host_id:"",display_name:"",public_origin:"",desk_origin:""};
const uuid = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i;
const validID = (value: string) => uuid.test(value) && value !== "00000000-0000-0000-0000-000000000000";
const validKey = (value?: string) => !!value && /^[a-z][a-z0-9-]{0,47}$/.test(value) && value.trim() === value;
const validName = (value: string) => value.trim().length > 0 && Array.from(value.trim()).length <= 120 &&
  !/[\p{Cc}\p{Cs}\u2028\u2029\ufffe\uffff]/u.test(value);

function safeOrigin(raw: string) {
  if (!/^https?:\/\/(?:[a-z\d.-]+|\[[a-f\d:.]+\])(?::[1-9]\d{0,4})?$/i.test(raw)) return;
  try {
    const value = new URL(raw);
    const host = value.hostname.toLowerCase().replace(/\.$/, "");
    const loopback = host === "localhost" || /^127\.(?:\d{1,3}\.){2}\d{1,3}$/.test(host) || host === "[::1]" ||
      /^\[::ffff:7f[\da-f]{2}:[\da-f]{1,4}\]$/.test(host);
    if (value.protocol !== "https:" && !loopback) return;
    if (!host.startsWith("[") && (host.length > 253 || host.split(".").some(label=>!/^[a-z\d](?:[a-z\d-]{0,61}[a-z\d])?$/.test(label)))) return;
    value.hostname = host;
    return value.origin;
  } catch {
    // Invalid input is reported beside the field.
  }
}

function readSite(value: unknown): Site {
  if (typeof value !== "object" || value === null) throw new Error("Invalid network entry");
  const row = value as Partial<Site>;
  if (typeof row.site_id !== "string" || !validID(row.site_id) || typeof row.host_id !== "string" || !validID(row.host_id) ||
      typeof row.display_name !== "string" || typeof row.public_origin !== "string" || typeof row.desk_origin !== "string" ||
      row.version == null || !/^[1-9]\d*$/.test(String(row.version)) ||
      (row.provision_key !== undefined || row.provision_state !== undefined) &&
      (typeof row.provision_key !== "string" || !validKey(row.provision_key) ||
       (row.provision_state !== "pending" && row.provision_state !== "installed" && row.provision_state !== "ready"))) throw new Error("Invalid network entry");
  return {site_id:row.site_id,host_id:row.host_id,display_name:row.display_name,public_origin:row.public_origin,
    desk_origin:row.desk_origin,version:row.version,provision_key:row.provision_key,provision_state:row.provision_state,can_cancel:row.can_cancel === true};
}

async function readPage(after: string, signal: AbortSignal): Promise<Page> {
  const query = new URLSearchParams({limit:"25"});
  if (after) query.set("after", after);
  const response = await api<unknown>(endpoint+"?"+query, "GET", undefined, undefined, signal);
  const page = response as {items?:unknown[]; next?:unknown} | null;
  if (!Array.isArray(page?.items) || page.next !== undefined && (typeof page.next !== "string" || !validID(page.next) || page.next <= after)) {
    throw new Error("Invalid network page");
  }
  return {items:page.items.map(readSite), next:page.next as string | undefined};
}

function mergeSites(current: Site[], incoming: Site[]) {
  const rows = new Map(current.map(site => [site.site_id, site]));
  for (const site of incoming) rows.set(site.site_id, site);
  return [...rows.values()].sort((a,b) => a.site_id.localeCompare(b.site_id));
}

/** Displays the private directory and saves metadata for an existing site. */
export function Network({primaryID,onDirty,onBusy}:{primaryID:string | undefined; onDirty:(value:boolean)=>void; onBusy:(value:boolean)=>void}) {
  const t = useMessages(messages);
  const {locale} = useDeskLanguage();
  const [items,setItems] = useState<Site[]>();
  const [next,setNext] = useState("");
  const [editor,setEditor] = useState<Editor>();
  const [latest,setLatest] = useState<Site>();
  const [conflict,setConflict] = useState(false);
  const [notice,setNotice] = useState<Notice>();
  const [pending,setPending] = useState(false);
  const [revoked,setRevoked] = useState(false);
  const active = useRef<AbortController | undefined>(undefined);
  const {draft,saved,mode} = editor ?? {};
  const provisioning = mode === "provision";
  const baseline: Draft = saved ?? empty;
  const dirty = !!draft && (!!draft.key || (Object.keys(empty) as (keyof Draft)[]).some(key => draft[key] !== baseline[key]));
  const publicLink = draft && safeOrigin(draft.public_origin);
  const deskLink = draft && safeOrigin(draft.desk_origin);
  const incompatibleOrigins = publicLink && deskLink && publicLink !== deskLink &&
    new URL(publicLink).hostname === new URL(deskLink).hostname;
  const editorForm = useRef<HTMLFormElement>(null);
  const editingAddress = draft ? `${saved?.site_id ?? "new"}/${mode}` : "";
  useEffect(() => {
    if (editingAddress && !editorForm.current?.contains(document.activeElement)) {
      editorForm.current?.querySelector<HTMLInputElement>("input:not([readonly])")?.focus();
    }
  }, [editingAddress]);
  const complete = !!draft && (provisioning ? validKey(draft.key) : validID(draft.site_id) && validID(draft.host_id)) &&
    validName(draft.display_name) && !!publicLink && !!deskLink && !incompatibleOrigins;

  useEffect(() => {onDirty(dirty); return () => onDirty(false);}, [dirty,onDirty]);
  useEffect(() => {onBusy(pending); return () => onBusy(false);}, [pending,onBusy]);

  function denied(error: unknown) {
    if (!(error instanceof APIError) || error.status !== 401 && error.status !== 403) return false;
    setRevoked(true);
    setItems(undefined);
    setEditor(undefined);
    setLatest(undefined);
    setNotice("Your network access is no longer available.");
    return true;
  }

  async function load(after = "") {
    const request = new AbortController();
    active.current?.abort();
    active.current = request;
    setPending(true);
    setNotice(undefined);
    try {
      const page = await readPage(after, request.signal);
      if (request.signal.aborted) return;
      setItems(rows => mergeSites(after ? rows ?? [] : [], page.items));
      setNext(page.next ?? "");
    } catch (error) {
      if (!request.signal.aborted && !denied(error)) setNotice("Could not load the network directory.");
    } finally {
      if (!request.signal.aborted) setPending(false);
    }
  }

  useEffect(() => {
    void load();
    return () => active.current?.abort();
  }, []);

  function pick(value?: Editor) {
    if (dirty && !window.confirm(t("Discard your unsaved directory edits?"))) return;
    setEditor(value);
    setConflict(false);
    setLatest(undefined);
    setNotice(undefined);
  }

  async function activate(item: Site) {
    if (pending || revoked || !window.confirm(t("Have you checked both the public page and Desk sign-in for {name}?", {name:item.display_name}))) return;
    const request = new AbortController();
    active.current = request;
    setPending(true);
    setNotice(undefined);
    try {
      const row = readSite(await api(endpoint+"/"+encodeURIComponent(item.site_id)+"/activate", "POST", {host_id:item.host_id}, item.version, request.signal));
      if (!request.signal.aborted) setItems(rows => mergeSites(rows ?? [], [row]));
    } catch (error) {
      if (!request.signal.aborted && !denied(error)) setNotice("Could not activate this site. Refresh sites and check the addresses.");
    } finally {
      if (!request.signal.aborted) setPending(false);
    }
  }

  async function remove(item: Site) {
    if (pending || revoked || item.site_id === primaryID || (dirty && saved?.site_id === item.site_id)) return;
    if (!window.confirm(t(item.provision_state === "pending"
      ? "Cancel the reservation for {name} and release its key and addresses?"
      : "Remove {name} from the directory? The installation and deployed routes will stay intact.", {name:item.display_name}))) return;
    const request = new AbortController();
    active.current = request;
    setPending(true);
    setNotice(undefined);
    try {
      await api(endpoint+"/"+encodeURIComponent(item.site_id), "DELETE", {host_id:item.host_id}, item.version, request.signal);
      if (request.signal.aborted) return;
      setItems(rows => rows?.filter(row => row.site_id !== item.site_id));
      if (saved?.site_id === item.site_id) pick();
      setNotice("Directory entry removed.");
    } catch (error) {
      if (!request.signal.aborted && !denied(error)) {
        if (item.provision_state === "pending" && error instanceof APIError && error.status === 409) {
          await reloadEntry(item, true);
          return;
        }
        setNotice("Could not remove this entry. Refresh sites to check for changes. Reservations cannot be cancelled once provisioning starts.");
      }
    } finally {
      if (!request.signal.aborted) setPending(false);
    }
  }

  async function save() {
    if (!draft || !dirty || revoked || !complete || saved?.provision_state === "pending" ||
        active.current?.signal.aborted || pending || conflict) return;
    const request = new AbortController();
    active.current = request;
    setPending(true);
    setNotice(undefined);
    try {
      const {site_id,host_id,key,display_name} = draft;
      const details = {display_name,public_origin:publicLink,desk_origin:deskLink};
      const value = provisioning
        ? await api<unknown>(provisions, "POST", {...details,key}, undefined, request.signal)
        : saved
          ? await api<unknown>(endpoint+"/"+encodeURIComponent(saved.site_id), "PUT", {...details,host_id}, saved.version, request.signal)
          : await api<unknown>(endpoint, "POST", {...details,site_id,host_id}, undefined, request.signal);
      if (request.signal.aborted) return;
      const row = readSite(value);
      setItems(rows => mergeSites(rows ?? [], [row]));
      setEditor(provisioning ? undefined : {draft:row,saved:row});
      setNotice(provisioning ? "Site reservation saved." : "Directory entry saved.");
    } catch (error) {
      if (request.signal.aborted || denied(error)) return;
      if (provisioning) {
        setNotice(error instanceof APIError && error.status === 409 ? "This key or address is already in use." : "Could not reserve this site.");
      } else if (error instanceof APIError && (error.status === 409 || error.status === 412)) {
        setConflict(!!saved);
        setNotice(saved ? "This site changed elsewhere. Your edits are still here." : "This site ID, host ID or address is already registered.");
      } else {
        setNotice("Could not save this directory entry.");
      }
    } finally {
      if (!request.signal.aborted) setPending(false);
    }
  }

  async function reloadEntry(entry: Site, cancellation = false) {
    const request = new AbortController();
    active.current = request;
    setPending(true);
    try {
      let after = "";
      do {
        const page = await readPage(after, request.signal);
        if (request.signal.aborted) return;
        const row = page.items.find(site => site.site_id === entry.site_id);
        if (row) {
          setItems(rows => mergeSites(rows ?? [],[row]));
          if (cancellation) {
            setNotice("The reservation changed. Review its updated status.");
            return;
          }
          if (String(row.version) === String(entry.version)) {
            setConflict(false);
            setNotice("This site ID, host ID or address is already registered.");
          } else setLatest(row);
          return;
        }
        after = page.next ?? "";
      } while (after && after < entry.site_id);
      setNotice("Could not load the network directory.");
    } catch (error) {
      if (!request.signal.aborted && !denied(error)) setNotice("Could not load the network directory.");
    } finally {
      if (!request.signal.aborted) setPending(false);
    }
  }

  function useLatest(keepEdits: boolean) {
    if (!latest || !draft) return;
    setEditor({saved:latest,draft:keepEdits ? {...draft,host_id:latest.host_id,site_id:latest.site_id} : latest});
    setConflict(false);
    setLatest(undefined);
    setNotice(undefined);
  }

  const success = notice === "Directory entry removed." || notice === "Directory entry saved." || notice === "Site reservation saved.";
  return <main id="main" className="ps-main ps-network" lang={locale}>
    <ScreenHeader title={t("Network sites")}>
      {!revoked && <p className="ps-screen-lead">{t("Register an existing site to keep its public and desk addresses in this directory.")}</p>}
      {notice && <Notice tone={success ? "success" : "error"}>{t(notice)}</Notice>}
    </ScreenHeader>
    {!revoked && <>
      {pending && <p role="status">{t("Loading network sites…")}</p>}
      {!items && !pending && <button type="button" className="rc-button" onClick={() => void load()}>{t("Retry")}</button>}
      <div className="ps-network-workspace">
      {items && <section className="ps-network-directory" aria-label={t("Network sites")}>
        <div className="ps-actions ps-network-toolbar">
          <button type="button" className="rc-button" disabled={pending} onClick={() => pick({draft:empty})}>{t("Register site")}</button>
          <button type="button" className="rc-button" disabled={pending} onClick={() => pick({draft:empty,mode:"provision"})}>{t("Reserve a new site")}</button>
          <button type="button" className="rc-button" disabled={pending} onClick={() => void load()}>{t("Refresh sites")}</button>
        </div>
        {items.length === 0 ? <p className="ps-network-empty">{t("No sites are registered in this directory.")}</p> :
          <ul className="ps-network-sites">{items.map(item => {
            const publicURL = safeOrigin(item.public_origin);
            const deskURL = safeOrigin(item.desk_origin);
            const awaitingProvision = item.provision_state === "pending";
            const installed = item.provision_state === "installed";
            return <li key={item.site_id}>
              <strong className="ps-network-name"><bdi>{item.display_name}</bdi></strong>
              {item.provision_state && <p><span className={awaitingProvision || installed ? "ps-badge is-pending" : "ps-badge"}>{t(awaitingProvision ? "Pending provisioning" : installed ? "Installed, awaiting routing" : "Ready")}</span> · <code>{item.provision_key}</code></p>}
              {awaitingProvision && <>
                <p><bdi>{item.public_origin}</bdi> · <bdi>{item.desk_origin}</bdi></p>
                <p>{t(item.can_cancel ? "A host operator completes setup with this local command and supplies the target database and initial account." : "Resume provisioning against the original database. This reservation is already bound.")}</p>
                <code>pressprout network provision --key {item.provision_key}</code>
              </>}
              {installed && <>
                <p><bdi>{item.public_origin}</bdi> · <bdi>{item.desk_origin}/admin/</bdi></p>
                <p>{t("Deploy routes for both addresses, using the backend map or your external router. Check the public page and Desk sign-in before activating.")}</p>
                <button type="button" className="rc-button" disabled={pending || saved?.site_id === item.site_id} onClick={() => void activate(item)}>{t("Activate {name}", {name:item.display_name})}</button>
              </>}
              <div className="ps-actions ps-network-links">
                {!awaitingProvision && !installed && publicURL && <a href={publicURL} referrerPolicy="no-referrer">{t("Open public site")} <bdi>{publicURL}</bdi></a>}
                {!awaitingProvision && !installed && deskURL && <a href={deskURL + "/admin/"} referrerPolicy="no-referrer">{t("Open desk")} <bdi>{deskURL}/admin/</bdi></a>}
                <button type="button" className="rc-button" disabled={pending || awaitingProvision} onClick={() => pick({draft:item,saved:item})}>{t("Edit {name}", {name:item.display_name})}</button>
                {item.site_id !== primaryID && (!awaitingProvision || item.can_cancel) && <button type="button" className="ps-link-button ps-danger-link"
                  disabled={pending || dirty && saved?.site_id === item.site_id} onClick={() => void remove(item)}>
                  {t(awaitingProvision ? "Cancel reservation for {name}" : "Unregister {name}", {name:item.display_name})}
                </button>}
              </div>
            </li>;
          })}</ul>}
        {next && <button type="button" className="rc-button" disabled={pending} onClick={() => void load(next)}>{t("Show more sites")}</button>}
      </section>}
      {draft && <form className="ps-network-editor" ref={editorForm} onSubmit={event => {event.preventDefault(); void save();}}>
        <fieldset disabled={pending}>
          <legend>{t(provisioning ? "Reserve a new site" : saved ? "Edit directory entry" : "Register site")}</legend>
          <FormTable>
          {([
            ...(provisioning ? [["key","Provision key", validKey(draft.key), "Use 1 to 48 lowercase letters, digits or hyphens. Start with a letter."]] as const : [
              ["site_id","Site ID", validID(draft.site_id), "Enter a nonzero UUID."],
              ["host_id","Host ID", validID(draft.host_id), "Enter a nonzero UUID."],
            ] as const),
            ["display_name","Display name", validName(draft.display_name), "Enter a name of up to 120 characters."],
            ["public_origin","Public origin", !!publicLink, "Use an HTTPS origin or a loopback HTTP origin without a path."],
            ["desk_origin","Desk origin", !!deskLink, "Use an HTTPS origin or a loopback HTTP origin without a path."],
          ] as const).map(([key,label,valid,help]) => <FormTableRow key={key} label={t(label)}
            description={(key === "key" || (key === "public_origin" || key === "desk_origin") && !saved || draft[key] && !valid) ? t(help) : undefined}>
            {control => <input {...control} className="form-control" type="text" value={draft[key] ?? ""} readOnly={!!saved && (key === "site_id" || key === "host_id")}
              required aria-invalid={!!draft[key] && !valid}
              onChange={event => setEditor({saved,mode,draft:{...draft,[key]:event.target.value}})}/>}
          </FormTableRow>)}
          </FormTable>
          {incompatibleOrigins && <p className="rc-form-error">{t("Use the same origin or different hostnames for the public site and desk.")}</p>}
          <FormActions>
            <button type="submit" className="ps-primary btn btn-primary" disabled={!dirty || conflict || !complete}>
              {t(provisioning ? "Save site reservation" : "Save directory entry")}</button>
            <button type="button" className="rc-button" onClick={() => pick()}>{t("Cancel")}</button>
          </FormActions>
        </fieldset>
        {conflict && saved && !latest && <button type="button" className="rc-button" disabled={pending} onClick={() => void reloadEntry(saved)}>{t("Reload saved details")}</button>}
        {latest && <PostBox title={t("Latest saved details")} className="ps-network-latest">
          <p><bdi>{latest.display_name}</bdi> · <bdi>{latest.public_origin}</bdi> · <bdi>{latest.desk_origin}</bdi></p>
          <div className="ps-actions">
            <button type="button" className="rc-button" onClick={() => useLatest(true)}>{t("Keep my edits")}</button>
            <button type="button" className="rc-button" onClick={() => useLatest(false)}>{t("Use saved details")}</button>
          </div>
        </PostBox>}
      </form>}
      </div>
    </>}
  </main>;
}
