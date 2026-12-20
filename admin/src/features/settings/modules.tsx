import {useCallback, useEffect, useState} from "react";
import {FormTable, FormTableRow, Notice, PostBox, ScreenHeader, Switch} from "@rcooler/react-admin";
import {api, errorText} from "../../api";
import {DeskIcon} from "../../desk-icons";
import type {DeskIconName} from "../../desk-icons";
import {useDeskLanguage, useMessages} from "../../desk-language";
import {useAdminPatternLabels} from "../../desk/admin-pattern-labels";
import type {ModuleID} from "../../desk/modules";
import {modulesMessages} from "./modules-messages";

/** One built-in module as GET /site/modules lists it. */
export interface SiteModule {
  id: ModuleID; title: string; description: string; dependencies: ModuleID[]; default: boolean; capability?: string;
  server_config: string[]; on: boolean; configured: boolean;
}
export interface CompiledModule {id: string; kind: "compiled" | "host"; version?: string; enabled: boolean}
export interface SiteModules {modules: SiteModule[]; compiled: CompiledModule[]}

type Key = Parameters<ReturnType<typeof useMessages<typeof modulesMessages>>>[0];

/** The catalog texts of each module's title and description, the server's English copies. */
const moduleTexts: Readonly<Record<ModuleID, {title: Key; description: Key}>> = {
  "forms": {title: "Forms", description: "Public forms, submissions and their notifications."},
  "announcements": {title: "Announcements", description: "Schedule banners, cards and dialogs for public pages."},
  "discussion": {title: "Discussion", description: "Visitor comments, moderation and comment feeds."},
  "downloads": {title: "Downloads", description: "Download packages, grants, quotas, terms and the S3 mirror."},
  "analytics": {title: "Analytics", description: "Built-in site statistics and the 404 monitor."},
  "consent": {title: "Consent", description: "The consent banner, regional policy and vendor tags such as GA4, Google Tag Manager, Google Ads, Clarity, UET, pixels and embeds."},
  "headless-api": {title: "Headless API", description: "The anonymous public content API, its CORS origins and /llms.txt."},
  "api-keys": {title: "Integration keys", description: "Personal integration keys for scripts and frontends."},
  "agents": {title: "Agents", description: "Remote MCP with OAuth, agent connections, the approval inbox and the editorial MCP bridge."},
  "ai-assistant": {title: "AI assistant", description: "Editorial AI text: suggestions, composition, insertions and writing guides."},
  "image-generation": {title: "Image generation", description: "Local image generation jobs for the media library."},
  "semantic-search": {title: "Semantic search", description: "Hybrid vector search for readers; keyword search stays on."},
  "quality": {title: "Content quality", description: "Content quality findings, assignments and sweeps."},
  "import": {title: "Import", description: "WordPress, ACF, feed and upload imports, and WordPress feed compatibility."},
  "syndication": {title: "Syndication", description: "Signed cross-site publication feeds."},
  "sso": {title: "Single sign-on", description: "OpenID Connect sign-in for the desk."},
  "network": {title: "Network", description: "The multi-site directory and site provisioning."},
  "collaboration": {title: "Collaboration", description: "Editing presence, held places and live merge of saves."},
  "sections": {title: "Site sections", description: "Section layouts, navigation and token sets inherited down the page tree; the page tree itself stays on."},
  "aegrail-gate": {title: "Aegrail Gate", description: "The built-in firewall. It filters public requests once the server runs with --aegrail-gate-state; until then every request passes."},
};

const moduleIcons: Readonly<Record<ModuleID, DeskIconName>> = {
  "forms": "inbox",
  "announcements": "announcements",
  "discussion": "contributions",
  "downloads": "downloads",
  "analytics": "analytics",
  "consent": "shield",
  "headless-api": "plug",
  "api-keys": "key",
  "agents": "bot",
  "ai-assistant": "sparkles",
  "image-generation": "media",
  "semantic-search": "search",
  "quality": "quality",
  "import": "fileImport",
  "syndication": "network",
  "sso": "lock",
  "network": "network",
  "collaboration": "users",
  "sections": "sections",
  "aegrail-gate": "security",
};

const moduleGroups: readonly {key: string; title: Key; icon: DeskIconName; ids: readonly ModuleID[]}[] = [
  {key: "content", title: "Content & editorial", icon: "articles", ids: ["forms", "announcements", "discussion", "downloads", "quality", "sections", "collaboration"]},
  {key: "ai", title: "AI & search", icon: "sparkles", ids: ["ai-assistant", "image-generation", "semantic-search"]},
  {key: "integrations", title: "Analytics, privacy & APIs", icon: "plug", ids: ["analytics", "consent", "headless-api", "api-keys", "agents", "syndication", "import"]},
  {key: "security", title: "Access, security & network", icon: "security", ids: ["sso", "network", "aegrail-gate"]},
];

// Settings › Modules: every built-in module with a switch, and the compiled modules of this
// build. Turning a module off hides its screens and stops its routes, commands and jobs; its data
// stays. The session is read again after a change so the menu follows.
export function ModulesScreen({refreshSession}: {refreshSession: () => Promise<void>}) {
  const t = useMessages(modulesMessages);
  const {locale} = useDeskLanguage();
  const labels = useAdminPatternLabels();
  const [state, setState] = useState<SiteModules>();
  const [loadFailed, setLoadFailed] = useState(false);
  const [pending, setPending] = useState<string>();
  const [outcome, setOutcome] = useState<{saved: true; text: string} | {saved: false; error: unknown}>();
  const [revision, setRevision] = useState(0);
  useEffect(() => {
    const controller = new AbortController();
    setLoadFailed(false);
    api<SiteModules>("/site/modules", "GET", undefined, undefined, controller.signal).then(result => {
      if (!controller.signal.aborted) setState(result);
    }, () => { if (!controller.signal.aborted) setLoadFailed(true); });
    return () => controller.abort();
  }, [revision]);
  const title = useCallback((id: string) => {
    const texts = moduleTexts[id as ModuleID];
    return texts ? t(texts.title) : id;
  }, [t]);
  const change = async (module: SiteModule, on: boolean) => {
    setPending(module.id);
    setOutcome(undefined);
    try {
      setState(await api<SiteModules>(`/site/modules/${module.id}`, "PUT", {on}));
      setOutcome({saved: true, text: on ? t("{module} is on.", {module: title(module.id)}) : t("{module} is off.", {module: title(module.id)})});
      await refreshSession();
    } catch (error) {
      setOutcome({saved: false, error});
    } finally {
      setPending(undefined);
    }
  };
  const list = new Intl.ListFormat(locale, {type: "conjunction"});

  return <main id="main" className="ps-main ps-settings-screen ps-modules-screen" lang={locale}>
    <ScreenHeader title={t("Modules")}>
      {outcome?.saved && <Notice tone="success" dismissLabel={labels.dismiss} onDismiss={() => setOutcome(undefined)}>{outcome.text}</Notice>}
      {outcome && !outcome.saved && <Notice tone="error">{t("Could not change the module.")} <span lang="en">{errorText(outcome.error)}</span></Notice>}
      {loadFailed && <Notice tone="error">
        <p>{t("Could not load the modules.")}</p>
        <button type="button" className="rc-button" onClick={() => setRevision(value => value + 1)}>{t("Retry")}</button>
      </Notice>}
    </ScreenHeader>
    <p className="ps-settings-note">{t("Turn on only the features this site uses. A module that is off hides its screens, its public addresses answer 404, its commands refuse and its jobs wait; its data stays and returns when you turn it on again.")}</p>
    {!state && !loadFailed && <p role="status">{t("Loading modules…")}</p>}
    {state && (() => {
      const byID = new Map(state.modules.map(m => [m.id, m]));
      const placed = new Set<string>();
      const groups = moduleGroups.map(group => {
        const items = group.ids.map(id => byID.get(id)).filter((m): m is SiteModule => Boolean(m));
        items.forEach(m => placed.add(m.id));
        return {...group, items};
      }).filter(group => group.items.length > 0);
      const rest = state.modules.filter(m => !placed.has(m.id));
      if (rest.length > 0) groups.push({key: "other", title: "Other modules", icon: "plug", ids: [], items: rest});
      return <div className="ps-modules-builtin ps-modules-groups">
        {groups.map(group => <PostBox key={group.key} title={t(group.title)}>
          <FormTable>
            {group.items.map(module => {
              const texts = moduleTexts[module.id];
              const status = !module.on ? t("Off") : module.configured ? t("On") : t("On, needs server configuration");
              const icon = moduleIcons[module.id] ?? "plug";
              return <FormTableRow key={module.id} label={<span className="ps-inline-icon-heading"><DeskIcon name={icon} size={15}/><span>{texts ? t(texts.title) : module.title}</span></span>}
                description={<>
                  {texts ? t(texts.description) : <span lang="en">{module.description}</span>}
                  {module.dependencies.length > 0 && <> {t("Needs {modules}.", {modules: list.format(module.dependencies.map(title))})}</>}
                  {module.server_config.length > 0 && <> {t("Server settings: {settings}.", {settings: list.format(module.server_config.map(setting => `--${setting}`))})}</>}
                </>}>
                {control => <div className="ps-module-switch" data-module={module.id}>
                  <Switch {...control} checked={module.on} disabled={pending !== undefined}
                    aria-label={module.on ? t("Turn {module} off", {module: title(module.id)}) : t("Turn {module} on", {module: title(module.id)})}
                    onChange={checked => void change(module, checked)}/>
                  <span className={module.on && !module.configured ? "ps-badge is-pending" : "ps-badge"} data-status>{status}</span>
                </div>}
              </FormTableRow>;
            })}
          </FormTable>
        </PostBox>)}
      </div>;
    })()}
    {state && <PostBox title={t("Compiled modules")} className="ps-modules-compiled">
      <p className="ps-settings-note">{t("These modules are part of this build. Change them with the module enable and module disable commands.")}</p>
      {state.compiled.length === 0 ? <p>{t("No compiled modules.")}</p> : <ul className="ps-modules-compiled-list">
        {state.compiled.map(module => <li key={module.id}>
          <code>{module.id}</code> {module.version && <span>{t("Version {version}", {version: module.version})}</span>} <span className="ps-badge">{module.enabled ? t("On") : t("Off")}</span>
        </li>)}
      </ul>}
    </PostBox>}
  </main>;
}
