import {useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState} from "react";
import {ListTable, Notice, PostBox, ScreenHeader, SegmentedControl} from "@rcooler/react-admin";
import {APIError, can} from "../../api";
import type {ContentType} from "../../api";
import {useMessages} from "../../desk-language";
import {languageName} from "../../desk-language-packs";
import {useAdminPatternLabels} from "../../desk/admin-pattern-labels";
import type {DeskScreenContext} from "../../desk/registry";
import {moduleOn} from "../../desk/modules";
import {deskHref} from "../../desk/router";
import {SortableTree} from "../menus/ui/sortable-tree";
import {availableMoves, moveNode} from "../menus/ui/tree-moves";
import type {TreeMove} from "../menus/ui/tree-moves";
import {useAnnouncer} from "../menus/ui/use-announcer";
import {buildPageTree, displayItem, languageState, maxPageTreeDepth, parentMap, placementOf, placementParents, sectionChain} from "./page-tree-model";
import type {LanguageState, PageNode} from "./page-tree-model";
import {loadPageTree, placePage, removePage} from "./pages-api";
import type {PageTreeData, PageTreeNodeData} from "./pages-api";
import {pagesMessages} from "./pages-messages";
import {GardenMoveDialog} from "../settings/garden-move-dialog";
import {gardensMessages} from "../settings/gardens-messages";

// Pages › Page tree: every language shares one tree of translation groups. A drag or a move
// button saves at once against the tree version; a stale version reloads the tree. The tree
// widget is the menus screen's (web-kit has no tree yet).

type Message = Extract<keyof typeof pagesMessages, string>;

const maxPageTreeNodes = 5000;

function problemType(error: unknown) {
  return error instanceof APIError ? (error.payload as {type?: string} | null)?.type : undefined;
}

const stateLabels: Record<LanguageState, Message> = {
  published: "Published", changed: "Changed since publication", draft: "Draft", scheduled: "Scheduled", trash: "In Trash", missing: "Not translated",
};

/** Whether the reader may change the shared tree: content on a grant without a language. */
export function changesPageTree(session: DeskScreenContext["session"]): boolean {
  return can(session, "content") && !session.locale;
}

export function LanguageStates({data, locales}: {data: PageTreeNodeData; locales: readonly string[]}) {
  const t = useMessages(pagesMessages);
  const extra = data.items.map(item => item.locale).filter(locale => !locales.includes(locale));
  return <ul className="ps-page-tree-states">
    {[...locales, ...extra].map(locale => {
      const state = languageState(data.items.find(item => item.locale === locale));
      const label = t("{language}: {state}", {language: languageName(locale), state: t(stateLabels[state])});
      return <li key={locale} className={`ps-page-tree-state is-${state}`} title={label}>
        <span aria-hidden="true">{locale}</span><span className="visually-hidden">{label}</span>
      </li>;
    })}
  </ul>;
}

export function PageTreeScreen({context}: {context: DeskScreenContext}) {
  const {activeGarden, gardenKey} = context;
  const activeGardenKey = activeGarden ? activeGarden.key : (gardenKey && gardenKey !== "all" ? gardenKey : "");
  return <PageTreeScreenBody key={activeGardenKey} context={context} activeGardenKey={activeGardenKey}/>;
}

function PageTreeScreenBody({context, activeGardenKey}: {context: DeskScreenContext; activeGardenKey: string}) {
  const t = useMessages(pagesMessages);
  const tg = useMessages(gardensMessages);
  const labels = useAdminPatternLabels();
  const {session, activeGarden, types, articles, setBusy} = context;
  const multiGarden = (session.gardens?.length ?? 0) > 1;
  const languages = activeGarden ? activeGarden.languages : session.site_languages;
  const locales = useMemo(() => languages?.locales.length ? languages.locales : ["en"], [languages]);
  const defaultLocale = languages?.default ?? locales[0];
  const [titleLocale, setTitleLocale] = useState(defaultLocale);
  const [tree, setTree] = useState<PageTreeData>();
  const [nodes, setNodes] = useState<PageNode[]>([]);
  const [cursors, setCursors] = useState([""]);
  const [outsideType, setOutsideType] = useState("");
  const [addUnder, setAddUnder] = useState("");
  const [failed, setFailed] = useState(false);
  const [attempt, setAttempt] = useState(0);
  const [pending, setPending] = useState(false);
  const [problem, setProblem] = useState<Message | {completed: number; total: number; title: string; cause: Message}>();
  const [movingBranch, setMovingBranch] = useState<string>();
  const [moveNotice, setMoveNotice] = useState("");
  const [selected, setSelected] = useState<ReadonlySet<string>>(new Set());
  const {announce, region} = useAnnouncer();
  const writable = changesPageTree(session);
  const sectionsOn = moduleOn(session, "sections");
  const root = useRef<HTMLElement>(null);
  const pendingFocus = useRef<{id: string; direction: TreeMove} | undefined>(undefined);
  useLayoutEffect(() => {
    const focus = pendingFocus.current;
    if (!focus || pending || !tree) return;
    pendingFocus.current = undefined;
    const row = root.current?.querySelector(`[data-page-tree-node="${CSS.escape(focus.id)}"]`);
    const control = row?.querySelector<HTMLElement>(`[data-move="${focus.direction}"]`) ??
      row?.querySelector<HTMLElement>("[data-move]") ?? row?.querySelector<HTMLElement>("button");
    control?.focus();
  }, [pending, tree]);

  const apply = useCallback((data: PageTreeData) => {
    setTree(data);
    setNodes(buildPageTree(data.nodes));
    setSelected(previous => new Set([...previous].filter(id => data.outside.some(node => node.translation_group_id === id))));
  }, []);

  useEffect(() => {
    const controller = new AbortController();
    setFailed(false);
    loadPageTree(controller.signal, cursors.at(-1), outsideType, activeGardenKey).then(data => { if (!controller.signal.aborted) apply(data); }).catch(() => { if (!controller.signal.aborted) setFailed(true); });
    return () => controller.abort();
  }, [apply, attempt, activeGardenKey]);
  useEffect(() => setBusy(pending), [pending, setBusy]);

  const nodeLimit = session.limits?.max_page_tree_nodes ?? maxPageTreeNodes;
  const depthLimit = session.limits?.max_page_tree_depth ?? maxPageTreeDepth;
  const typeLabel = (typeID: string) => types.find((type: ContentType) => type.type_id === typeID);
  const pageType = types.find(type => type.key === "page" && (type.namespace ?? "core") === "core");
  const title = useCallback((data: PageTreeNodeData) => displayItem(data, titleLocale, defaultLocale)?.title.trim() || t("(no title)"), [titleLocale, defaultLocale, t]);
  const choices = useMemo(() => writable ? placementParents(nodes, title, depthLimit) : [], [writable, nodes, title, depthLimit]);
  const parent = choices.find(option => option.id === addUnder);
  const remaining = Math.max(0, nodeLimit - (tree?.nodes.length ?? 0));
  const parents = useMemo(() => parentMap(tree?.nodes ?? []), [tree]);
  const sections = useMemo(() => tree?.sections ?? [], [tree]);

  async function showOutsidePage(page: number, type = outsideType) {
    if (!tree || pending) return;
    const next = page > cursors.length && tree.outside_next ? [...cursors, tree.outside_next] : cursors.slice(0, page);
    setPending(true);
    setFailed(false);
    try {
      const data = await loadPageTree(undefined, next.at(-1), type, activeGardenKey);
      setOutsideType(type);
      setProblem(undefined);
      setCursors(next);
      apply(data);
    } catch { setFailed(true); }
    finally { setPending(false); }
  }

  async function reload(message?: Message) {
    try {
      let next = cursors;
      let data = await loadPageTree(undefined, next.at(-1), outsideType, activeGardenKey);
      while (!data.outside.length && next.length > 1) {
        next = next.slice(0, -1);
        data = await loadPageTree(undefined, next.at(-1), outsideType, activeGardenKey);
      }
      setCursors(next);
      apply(data);
    }
    catch {
      // Only a successful read can supply matching rows and a revision after a write.
      setTree(undefined);
      setFailed(true);
    }
    if (message) setProblem(message);
  }

  async function save(group: string, parent: string | undefined, position: number, done: string) {
    if (!tree || pending) return;
    setPending(true);
    setProblem(undefined);
    try {
      await placePage(group, parent, position, tree.version);
      announce(done);
      await reload();
    } catch (error) {
      await reload(error instanceof APIError && error.status === 412
        ? "The tree changed while you were moving a page. Your move was not saved; try again." : "The page could not be moved.");
    } finally {
      setPending(false);
    }
  }

  function moved(next: PageNode[], id: string) {
    const place = placementOf(next, id);
    const node = next.length ? findNode(next, id) : undefined;
    if (!place || !node) return;
    setNodes(next);
    const parentNode = place.parent ? findNode(next, place.parent) : undefined;
    const name = title(node.data);
    const location = parentNode ? t("{title} is now under {parent}.", {title: name, parent: title(parentNode.data)})
      : t("{title} is now at the top level.", {title: name});
    void save(id, place.parent, place.position, location + " " + t("Position {position}.", {position: place.position + 1}));
  }

  function move(node: PageNode, direction: TreeMove) {
    pendingFocus.current = {id: node.id, direction};
    moved(moveNode(nodes, node.id, direction, depthLimit), node.id);
  }

  async function remove(node: PageNode) {
    if (!tree || pending) return;
    setPending(true);
    setProblem(undefined);
    try {
      await removePage(node.id, tree.version);
      announce(t("{title} removed from the tree.", {title: title(node.data)}));
      await reload();
    } catch (error) {
      await reload(error instanceof APIError && error.status === 412
        ? "The tree changed while you were moving a page. Your move was not saved; try again."
        : !sectionsOn && problemType(error) === "urn:pressprout:problem:site-section-root"
          ? "This page is a site section root. A site administrator can re-enable Site sections to manage it."
          : "The page could not be removed. A site section's root stays until the section is deleted.");
    } finally {
      setPending(false);
    }
  }

  async function add(groups: readonly string[]) {
    if (!tree || pending || groups.length > remaining) return;
    setPending(true);
    setProblem(undefined);
    let version = tree.version;
    let completed = 0;
    try {
      for (const group of groups) {
        version = (await placePage(group, parent?.id, Number.MAX_SAFE_INTEGER, version)).version;
        completed++;
        const data = tree.outside.find(node => node.translation_group_id === group);
        if (data) announce(parent
          ? t("{title} is now under {parent}.", {title: title(data), parent: parent.label})
          : t("{title} added to the tree.", {title: title(data)}));
      }
      setSelected(new Set());
      await reload();
    } catch (error) {
      const failedPage = tree.outside.find(node => node.translation_group_id === groups[completed]);
      const cause = error instanceof APIError && error.status === 412 ? "The tree changed. Review the updated tree and try again."
        : problemType(error) === "urn:pressprout:problem:page-tree-full" ? "The page tree is full."
        : "The page could not be moved.";
      setProblem({completed, total: groups.length, title: failedPage ? title(failedPage) : groups[completed], cause});
      await reload();
    } finally {
      setPending(false);
    }
  }

  const moveLabels: Record<TreeMove, Message> = {
    up: "Move up", down: "Move down", under: "Move under the page above", out: "Move out one level", top: "Move to the top",
  };

  const row = ({node, depth, dragged, dragHandle}: {node: PageNode; depth: number; dragged: boolean; dragHandle: object}) => {
    const name = title(node.data);
    const shown = displayItem(node.data, titleLocale, defaultLocale);
    const chain = sectionsOn ? sectionChain(node.id, parents, sections) : [];
    const own = chain[0]?.root_group_id === node.id ? chain[0] : undefined;
    const inherited = !own ? chain[0] : undefined;
    const type = node.data.type_id !== pageType?.type_id ? typeLabel(node.data.type_id) : undefined;
    const edit = node.data.items.find(item => item.locale === titleLocale) ?? shown;
    const moves = writable && !pending ? availableMoves(nodes, node.id, depthLimit) : new Set<TreeMove>();
    return <div className={`ps-page-tree-item${dragged ? " is-dragged" : ""}${own ? " is-section" : ""}`} data-page-tree-node={node.id} data-depth={depth}>
      <div className="ps-page-tree-bar" {...dragHandle}>
        {writable && <span className="ps-page-tree-grip" data-tree-grip aria-hidden="true">
          <svg width="14" height="18" viewBox="0 0 14 18" fill="currentColor"><circle cx="4" cy="4" r="1.6"/><circle cx="10" cy="4" r="1.6"/><circle cx="4" cy="9" r="1.6"/><circle cx="10" cy="9" r="1.6"/><circle cx="4" cy="14" r="1.6"/><circle cx="10" cy="14" r="1.6"/></svg>
        </span>}
        <span className="ps-page-tree-title">
          <strong lang={shown?.locale}>{name}</strong>
          {shown && shown.locale !== titleLocale && <span className="ps-muted"> ({shown.locale})</span>}
          {type && <span className="ps-page-tree-type">{t("Type: {type}", {type: type.label})}</span>}
          {own && <span className="ps-page-tree-badge">{t("Site section · {key}", {key: own.key})}</span>}
          {inherited && <span className="ps-page-tree-inherited">{t("In site section {key}", {key: inherited.key})}</span>}
        </span>
        <LanguageStates data={node.data} locales={locales}/>
      </div>
      <div className="ps-page-tree-actions">
        {edit && <button type="button" className="ps-page-tree-action" aria-label={t("Edit {title}", {title: name})} onClick={() => articles.open(edit.content_id)}>{t("Edit")}</button>}
        {!sectionsOn ? null : own ? <a className="ps-page-tree-action" href={deskHref(`pages/sections/edit/${own.key}`)} aria-label={t("Section settings for {title}", {title: name})}>{t("Section settings")}</a>
          : writable && <a className="ps-page-tree-action" href={deskHref("pages/sections/new", {root: node.id})} aria-label={t("Make {title} a site section", {title: name})}>{t("Make site section")}</a>}
        {moves.size > 0 && <span className="ps-page-tree-moves" role="group" aria-label={name}>
          {(["up", "down", "under", "out", "top"] as const).filter(direction => moves.has(direction)).map(direction =>
            <button key={direction} type="button" className="ps-page-tree-action" data-move={direction} onClick={() => move(node, direction)}>{t(moveLabels[direction])}</button>)}
        </span>}
        {writable && !own && multiGarden && <button type="button" className="ps-page-tree-action" disabled={pending}
          onClick={() => setMovingBranch(node.id)}>{tg("Move branch to garden")}</button>}
        {writable && !own && <button type="button" className="ps-page-tree-action is-danger" disabled={pending}
          aria-label={t("Remove {title} from the tree", {title: name})} onClick={() => void remove(node)}>{t("Remove from tree")}</button>}
      </div>
    </div>;
  };

  return <main ref={root} id="main" className="ps-main ps-page-tree" aria-labelledby="ps-page-tree-title">
    <ScreenHeader title={<span id="ps-page-tree-title">{t("Page tree")}</span>}
      action={sectionsOn ? {label: t("Site sections"), href: deskHref("pages/sections")} : undefined}>
      {problem && <Notice tone="error" onDismiss={() => setProblem(undefined)} dismissLabel={labels.dismiss}>{typeof problem === "string" ? t(problem)
        : t("Added {completed} of {total} pages. Could not add “{title}”. {cause}", {...problem, cause: t(problem.cause)})}</Notice>}
      {moveNotice && <Notice tone="success" onDismiss={() => setMoveNotice("")} dismissLabel={labels.dismiss}><p>{moveNotice}</p></Notice>}
      {!writable && <Notice tone="info">{t("You can read the page tree. Changing it needs content access for every language.")}</Notice>}
    </ScreenHeader>
    {region}
    <p className="ps-muted">{t("Drag a page to reorder it. Drag it right to place it under the page above. Moving a page never changes its address.")} {t("Every language shares one tree.")}</p>
    {locales.length > 1 && <div className="ps-page-tree-locale"><span aria-hidden="true">{t("Titles in")}</span>
      <SegmentedControl label={t("Titles in")} size="small" value={titleLocale}
        options={locales.map(locale => ({value: locale, label: locale, ariaLabel: languageName(locale)}))} onChange={setTitleLocale}/></div>}
    {!tree && !failed && <p role="status">{t("Loading the page tree…")}</p>}
    {failed && <Notice tone="error"><p>{t("Could not load the page tree.")}</p>
      <button type="button" className="rc-button" onClick={() => setAttempt(value => value + 1)}>{t("Retry")}</button></Notice>}
    {tree && <>
      <PostBox title={t("Page structure")} className="ps-page-tree-box">
        {nodes.length === 0 ? <p>{t("The tree is empty. Add pages from the list below.")}</p>
          : <SortableTree nodes={nodes} maxDepth={depthLimit} indent={28} label={t("Page structure")} disabled={!writable || pending}
            renderRow={row} ghostLabel={node => title(node.data)} onMove={(next, {id}) => moved(next, id)}/>}
      </PostBox>
      <h2 className="ps-page-tree-heading">{t("Pages outside the tree")}</h2>
      <div className="ps-page-tree-filters">
        <label>{t("Content type")}
          <select className="form-select" value={outsideType} disabled={pending} onChange={event => void showOutsidePage(1, event.target.value)}>
            <option value="">{pageType?.label ?? t("Pages")}</option>
            {types.filter(type => type !== pageType).map(type => <option key={type.type_id} value={type.type_id}>{type.label}</option>)}
          </select>
        </label>
        {writable && <label>{t("Add under")}
          <select className="form-select" value={parent?.id ?? ""} disabled={pending} onChange={event => setAddUnder(event.target.value)}>
            <option value="">{t("Top level")}</option>
            {choices.map(choice => <option key={choice.id} value={choice.id}>{choice.label}</option>)}
          </select>
        </label>}
      </div>
      {writable && <p role="status">{remaining === 0 ? t("The page tree is full.")
        : t("Spaces left in the tree: {remaining}", {remaining})}
        {selected.size > remaining && <> {t("Select fewer pages to fit the tree.")}</>}</p>}
      <ListTable label={t("Pages outside the tree")} className="ps-page-tree-outside" rows={tree.outside} rowKey={node => node.translation_group_id}
        rowLabel={node => title(node)} labels={labels.listTable}
        columns={[
          {key: "title", header: t("Title"), primary: true, render: node => {
            const shown = displayItem(node, titleLocale, defaultLocale);
            return shown
              ? <button type="button" className="ps-quiet" lang={shown.locale} style={{padding: 0, textAlign: "start"}}
                onClick={() => articles.open(shown.content_id)}>{title(node)}</button>
              : <span>{title(node)}</span>;
          }},
          {key: "languages", header: t("Languages"), render: node => <LanguageStates data={node} locales={locales}/>},
        ]}
        rowActions={writable ? node => [{key: "add", label: t("Add to tree"), ariaLabel: t("Add {title} to the tree", {title: title(node)}),
          disabled: pending || remaining === 0, onSelect: () => void add([node.translation_group_id])}] : undefined}
        selection={writable ? {selected, onChange: setSelected} : undefined}
        bulkActions={writable ? {label: labels.bulkActions, applyLabel: labels.apply, disabled: pending || remaining === 0 || selected.size > remaining, actions: [{value: "add", label: t("Add to tree")}],
          onApply: () => void add([...selected])} : undefined}
        empty={outsideType ? t("No results found.") : t("Every page is in the tree.")}
        pagination={{page: cursors.length, hasNext: !!tree.outside_next, labels: labels.paginationLabels, disabled: pending,
          onPage: target => void showOutsidePage(target)}}/>
    </>}
    {movingBranch && (
      <GardenMoveDialog
        session={session}
        mode="branch"
        branchRootGroupID={movingBranch}
        sourceGardenID={activeGarden?.garden_id}
        onCancel={() => setMovingBranch(undefined)}
        onMoved={({movedGroups, movedItems, targetGarden}) => {
          setMovingBranch(undefined);
          setMoveNotice(tg("Moved {groups} article group(s) ({items} edition(s)) to {garden}.", {
            groups: movedGroups, items: movedItems, garden: targetGarden.name,
          }));
          void reload();
        }}
      />
    )}
  </main>;
}

function findNode(nodes: readonly PageNode[], id: string): PageNode | undefined {
  for (const node of nodes) {
    if (node.id === id) return node;
    const below = findNode(node.children, id);
    if (below) return below;
  }
  return undefined;
}
