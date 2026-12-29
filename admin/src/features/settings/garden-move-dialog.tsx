import {useEffect, useId, useMemo, useState} from "react";
import {Notice, PostBox} from "@rcooler/react-admin";
import {errorText} from "../../api";
import type {GardenSummary, Session} from "../../api";
import {useMessages} from "../../desk-language";
import {useAdminPatternLabels} from "../../desk/admin-pattern-labels";
import {usableGardens} from "../../desk/garden-switcher";
import {loadPageTree} from "../pages/pages-api";
import {buildPageTree, displayItem, placementParents} from "../pages/page-tree-model";
import {chunkGroupIDs, moveContentToGarden, previewGardenMove} from "./gardens-api";
import type {GardenMovePreview, GardenMoveResult} from "./gardens-api";
import {gardensMessages} from "./gardens-messages";

export interface GardenMoveDialogProps {
  session: Session;
  mode: "articles" | "branch";
  groupIDs?: readonly string[];
  branchRootGroupID?: string;
  sourceGardenID?: string;
  onMoved: (result: {movedGroups: number; movedItems: number; targetGarden: GardenSummary}) => void;
  onCancel: () => void;
}

export function GardenMoveDialog({session, mode, groupIDs, branchRootGroupID, sourceGardenID, onMoved, onCancel}: GardenMoveDialogProps) {
  const t = useMessages(gardensMessages);
  const labels = useAdminPatternLabels();
  const id = useId();
  const gardens = useMemo(
    () => usableGardens(session).filter(g => g.state !== "separate" && g.garden_id !== sourceGardenID),
    [session, sourceGardenID],
  );
  const [targetID, setTargetID] = useState(() => gardens[0]?.garden_id ?? "");
  const [treeTarget, setTreeTarget] = useState<string>(mode === "branch" ? "__root__" : "__outside__");
  const [treeChoices, setTreeChoices] = useState<{id: string; label: string}[]>([]);
  const [pathOverrides, setPathOverrides] = useState<Record<string, string>>({});
  const [prefixText, setPrefixText] = useState("");
  const [pathPrefix, setPathPrefix] = useState<string>();
  const [preview, setPreview] = useState<GardenMovePreview>();
  const [previewPending, setPreviewPending] = useState(false);
  const [previewError, setPreviewError] = useState("");
  const [moving, setMoving] = useState(false);
  const [progress, setProgress] = useState<{done: number; total: number}>();
  const [moveError, setMoveError] = useState("");

  const normalizePrefix = (raw: string) => {
    const clean = raw.trim().replace(/^\/+|\/+$/g, "");
    return clean ? `/${clean}` : undefined;
  };
  const targetGarden = useMemo(() => gardens.find(g => g.garden_id === targetID), [gardens, targetID]);
  const batches = useMemo(() => mode === "branch" ? [] : chunkGroupIDs(groupIDs ?? []), [mode, groupIDs]);

  // Load target garden's page tree choices for optional re-attachment.
  useEffect(() => {
    if (!targetGarden) {
      setTreeChoices([]);
      return;
    }
    const ctrl = new AbortController();
    loadPageTree(ctrl.signal, "", "", targetGarden.key)
      .then(data => {
        if (ctrl.signal.aborted) return;
        const nodes = buildPageTree(data.nodes);
        const defLocale = targetGarden.languages.default || "en";
        const choices = placementParents(nodes, n => displayItem(n, defLocale, defLocale)?.title.trim() || "(no title)");
        setTreeChoices(choices.map(c => ({id: c.id, label: c.label})));
      })
      .catch(() => {
        if (!ctrl.signal.aborted) setTreeChoices([]);
      });
    return () => ctrl.abort();
  }, [targetGarden]);

  // Reset overrides and tree target when changing target garden.
  useEffect(() => {
    setTreeTarget(mode === "branch" ? "__root__" : "__outside__");
    setPathOverrides({});
    setMoveError("");
  }, [targetID, mode]);

  const cleanOverrides = useMemo(() => {
    const out: Record<string, string> = {};
    for (const [k, v] of Object.entries(pathOverrides)) {
      const trimmed = v.trim();
      if (trimmed) out[k] = trimmed;
    }
    return Object.keys(out).length ? out : undefined;
  }, [pathOverrides]);

  const treeRequestFields = useMemo(() => {
    if (treeTarget === "__outside__") return {};
    if (treeTarget === "__root__") return {attach_to_tree: true};
    return {target_parent_group_id: treeTarget};
  }, [treeTarget]);

  // Live preview whenever target garden, tree destination, or path overrides change.
  useEffect(() => {
    if (!targetID) return;
    if (mode === "branch" && !branchRootGroupID) return;
    if (mode === "articles" && batches.length === 0) return;
    const ctrl = new AbortController();
    setPreviewPending(true);
    setPreviewError("");
    const run = mode === "branch"
      ? previewGardenMove(targetID, {branch_root_group_id: branchRootGroupID, ...treeRequestFields, path_overrides: cleanOverrides, remove_path_prefix: pathPrefix}, ctrl.signal)
      : Promise.all(batches.map(batch =>
          previewGardenMove(targetID, {translation_group_ids: batch, ...treeRequestFields, path_overrides: cleanOverrides, remove_path_prefix: pathPrefix}, ctrl.signal),
        )).then((results): GardenMovePreview => ({
          ...results[0],
          can_move: results.every(r => r.can_move),
          moved_groups: results.reduce((sum, r) => sum + r.moved_groups, 0),
          published_count: results.reduce((sum, r) => sum + r.published_count, 0),
          detached_from_tree: results.reduce((sum, r) => sum + r.detached_from_tree, 0),
          attached_to_tree: results.reduce((sum, r) => sum + r.attached_to_tree, 0),
          blockers: results.flatMap(r => r.blockers),
          items: results.flatMap(r => r.items),
        }));
    run
      .then(res => { if (!ctrl.signal.aborted) setPreview(res); })
      .catch(err => { if (!ctrl.signal.aborted) { setPreview(undefined); setPreviewError(errorText(err)); } })
      .finally(() => { if (!ctrl.signal.aborted) setPreviewPending(false); });
    return () => ctrl.abort();
  }, [targetID, mode, branchRootGroupID, batches, treeRequestFields, cleanOverrides, pathPrefix]);

  const execute = async () => {
    const effectivePrefix = normalizePrefix(prefixText);
    if (effectivePrefix !== pathPrefix) {
      setPathPrefix(effectivePrefix);
      return;
    }
    if (!targetGarden || moving || !preview?.can_move) return;
    setMoving(true);
    setMoveError("");
    try {
      if (mode === "branch" && branchRootGroupID) {
        const res = await moveContentToGarden(targetGarden.garden_id, {
          branch_root_group_id: branchRootGroupID,
          ...treeRequestFields,
          path_overrides: cleanOverrides,
          remove_path_prefix: effectivePrefix,
        });
        onMoved({movedGroups: res.moved_groups, movedItems: res.moved_items, targetGarden});
        return;
      }
      const total = batches.reduce((sum, b) => sum + b.length, 0);
      let movedGroups = 0;
      let movedItems = 0;
      setProgress({done: 0, total});
      for (const batch of batches) {
        const res: GardenMoveResult = await moveContentToGarden(targetGarden.garden_id, {
          translation_group_ids: batch,
          ...treeRequestFields,
          path_overrides: cleanOverrides,
          remove_path_prefix: effectivePrefix,
        });
        movedGroups += res.moved_groups;
        movedItems += res.moved_items;
        setProgress({done: movedGroups, total});
      }
      onMoved({movedGroups, movedItems, targetGarden});
    } catch (err) {
      setMoveError(errorText(err));
    } finally {
      setMoving(false);
      setProgress(undefined);
    }
  };

  if (gardens.length === 0) {
    return (
      <PostBox title={t(mode === "branch" ? "Move branch to garden" : "Move to garden")} className="ps-garden-move-dialog">
        <Notice tone="info"><p>{t("No other gardens available to move into.")}</p></Notice>
        <div className="ps-actions">
          <button type="button" className="rc-button" onClick={onCancel}>{t("Cancel")}</button>
        </div>
      </PostBox>
    );
  }

  return (
    <PostBox title={t(mode === "branch" ? "Move branch to garden" : "Move to garden")} className="ps-garden-move-dialog">
      <p className="ps-muted">
        {t("All languages of each article move together. Published pages keep their revision and original publication date, and their old addresses redirect (308) automatically.")}
      </p>

      <div className="ps-garden-move-controls">
        <label htmlFor={`${id}-target`}>
          <span>{t("Target garden")}</span>
          <select
            id={`${id}-target`}
            className="rc-input"
            value={targetID}
            disabled={moving}
            onChange={e => setTargetID(e.target.value)}
          >
            {gardens.map(g => (
              <option key={g.garden_id} value={g.garden_id}>
                {g.name} ({g.full_address || "/"})
              </option>
            ))}
          </select>
        </label>

        <label htmlFor={`${id}-tree`}>
          <span>{t("Place in target page tree")}</span>
          <select
            id={`${id}-tree`}
            className="rc-input"
            value={treeTarget}
            disabled={moving}
            onChange={e => setTreeTarget(e.target.value)}
          >
            <option value="__outside__">{t("Leave outside page tree")}</option>
            <option value="__root__">{t("Top level of target tree")}</option>
            {treeChoices.map(c => (
              <option key={c.id} value={c.id}>{t("Under: {title}", {title: c.label})}</option>
            ))}
          </select>
        </label>

        <div>
          <label htmlFor={`${id}-prefix`}>
            <span>{t("Leave out this start of the address")}</span>
            <input
              id={`${id}-prefix`}
              className="rc-input"
              type="text"
              dir="ltr"
              placeholder="/products"
              aria-describedby={`${id}-prefix-help`}
              value={prefixText}
              disabled={moving}
              onChange={e => setPrefixText(e.target.value)}
              onBlur={() => setPathPrefix(normalizePrefix(prefixText))}
            />
          </label>
          <small id={`${id}-prefix-help`} className="ps-muted">
            {t("For a section whose address the garden takes over later: with {prefix}, the page {before} becomes {after} in the garden.",
              {prefix: "/products", before: "/products/pump", after: "/pump"})}
          </small>
        </div>
      </div>

      {previewPending && <p role="status" className="ps-muted">{t("Checking move…")}</p>}
      {previewError && (
        <Notice tone="error" dismissLabel={labels.dismiss} onDismiss={() => setPreviewError("")}>
          <p>{t("Could not preview the move.")} <span lang="en">{previewError}</span></p>
        </Notice>
      )}
      {moveError && (
        <Notice tone="error" dismissLabel={labels.dismiss} onDismiss={() => setMoveError("")}>
          <p><span lang="en">{moveError}</span></p>
        </Notice>
      )}

      {preview && (
        <div className="ps-garden-move-preview">
          <p>
            {t("Will move {groups} article group(s) ({items} language edition(s), {published} published).", {
              groups: preview.moved_groups,
              items: preview.items.length,
              published: preview.published_count,
            })}
            {preview.detached_from_tree > 0 && <> {t("Detaches {count} page(s) from the current page tree.", {count: preview.detached_from_tree})}</>}
            {preview.attached_to_tree > 0 && <> {t("Attaches {count} page(s) in the target garden's page tree.", {count: preview.attached_to_tree})}</>}
          </p>

          {preview.blockers.length > 0 && (
            <Notice tone="warning">
              <p><strong>{t("Cannot move yet")}</strong></p>
              <ul>
                {preview.blockers.map((b, i) => (
                  <li key={`${b.code}-${b.content_id ?? b.translation_group_id ?? i}`}>
                    <span lang="en">{b.message}</span>
                  </li>
                ))}
              </ul>
            </Notice>
          )}

          {preview.items.length > 0 && (
            <ul className="ps-garden-move-items">
              {preview.items.map(item => (
                <li key={item.content_id} className={item.path_conflict ? "ps-garden-move-item is-conflict" : "ps-garden-move-item"}>
                  <div className="ps-garden-move-item-head">
                    <strong lang={item.locale}>{item.title || "(no title)"}</strong>
                    <span className="ps-garden-badge">{item.locale}</span>
                    {item.has_schedule && <span className="ps-garden-badge">{t("Schedule")}</span>}
                    {item.has_password && <span className="ps-garden-badge">{t("Password")}</span>}
                  </div>
                  {item.published && (
                    <div className="ps-garden-move-paths">
                      <span className="ps-muted">{t("Current address")}: <code>{item.current_public_url || item.current_path}</code></span>
                      <span> → {t("New address")}: <code>{item.target_public_url || item.target_path}</code></span>
                    </div>
                  )}
                  {(item.path_conflict || pathOverrides[item.content_id] !== undefined) && item.published && (
                    <label className="ps-garden-move-override">
                      <span>{t("Choose another path")}</span>
                      <input
                        type="text"
                        className="rc-input"
                        value={pathOverrides[item.content_id] ?? item.target_path ?? ""}
                        disabled={moving}
                        onChange={e => setPathOverrides(prev => ({...prev, [item.content_id]: e.target.value}))}
                      />
                    </label>
                  )}
                </li>
              ))}
            </ul>
          )}
        </div>
      )}

      <div className="ps-actions">
        <button
          type="button"
          className="rc-button rc-button-primary"
          disabled={moving || previewPending || !preview?.can_move}
          onClick={() => void execute()}
        >
          {moving && progress
            ? t("Moving… ({done}/{total})", {done: progress.done, total: progress.total})
            : t("Move now")}
        </button>
        <button type="button" className="rc-button" disabled={moving} onClick={onCancel}>{t("Cancel")}</button>
      </div>
    </PostBox>
  );
}
