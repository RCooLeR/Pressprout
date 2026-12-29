// The site's theme selection and the reviewed change to it. A change is proposed, reviewed with
// its exact release digest, then applied with the generation the reader saw: a 412 reloads the
// selection and asks for a new review.
import {useCallback, useEffect, useRef, useState} from "react";
import {APIError, errorText} from "../../api";
import type {ThemeRelease, ThemeSelection} from "./themes-api";
import {activateRelease, loadSelection, rollBack} from "./themes-api";

export type ProposedChange = {action: "activate"; release: ThemeRelease} |
  {action: "rollback"; release: ThemeRelease | null} | {action: "restore-default"; release: null};
export type SelectionNotice = "Theme release activated." | "The previous release was restored." | "The default theme was restored." |
  "The theme selection changed. Review the updated releases before applying a change.";

export interface ThemeSelectionState {
  selection?: ThemeSelection;
  readProblem: string;
  writeProblem: string;
  notice?: SelectionNotice;
  approval?: ProposedChange;
  busy: boolean;
  /** Rollback needs an earlier generation; the first activation rolls back to the default theme. */
  canRollback: boolean;
  refresh: () => void;
  review: (change: ProposedChange) => void;
  cancel: () => void;
  apply: () => Promise<void>;
  activateNow: (release: ThemeRelease) => Promise<boolean>;
  dismissNotice: () => void;
}

export function useThemeSelection(onBusy: (busy: boolean) => void): ThemeSelectionState {
  const [selection, setSelection] = useState<ThemeSelection>();
  const [reload, setReload] = useState(0);
  const [readProblem, setReadProblem] = useState("");
  const [writeProblem, setWriteProblem] = useState("");
  const [notice, setNotice] = useState<SelectionNotice>();
  const [approval, setApproval] = useState<ProposedChange>();
  const [busy, setBusy] = useState(false);
  const mutation = useRef<AbortController>(null);

  useEffect(() => {
    const controller = new AbortController();
    loadSelection(controller.signal).then(result => {
      if (!controller.signal.aborted) setSelection(result);
    }, error => {
      if (!controller.signal.aborted) setReadProblem(errorText(error));
    });
    return () => controller.abort();
  }, [reload]);
  useEffect(() => { onBusy(busy); }, [busy, onBusy]);
  useEffect(() => () => { mutation.current?.abort(); onBusy(false); }, [onBusy]);

  const refresh = useCallback(() => {
    setApproval(undefined);
    setSelection(undefined);
    setReadProblem("");
    setReload(value => value + 1);
  }, []);
  const review = useCallback((change: ProposedChange) => {
    setNotice(undefined);
    setWriteProblem("");
    setApproval(change);
  }, []);
  const cancel = useCallback(() => setApproval(undefined), []);
  const dismissNotice = useCallback(() => setNotice(undefined), []);

  const apply = useCallback(async () => {
    if (!selection || !approval || mutation.current) return;
    const controller = new AbortController();
    mutation.current = controller;
    setBusy(true);
    setNotice(undefined);
    setWriteProblem("");
    const rollback = approval.action !== "activate";
    try {
      const saved = rollback ? await rollBack(selection.generation, approval.action === "restore-default", controller.signal) :
        await activateRelease(approval.release, selection.generation, controller.signal);
      if (controller.signal.aborted) return;
      setSelection(saved);
      setApproval(undefined);
      setNotice(rollback ? (saved.active ? "The previous release was restored." : "The default theme was restored.") : "Theme release activated.");
    } catch (error) {
      if (controller.signal.aborted) return;
      if (error instanceof APIError && error.status === 412) {
        setNotice("The theme selection changed. Review the updated releases before applying a change.");
      } else setWriteProblem(errorText(error));
      // Re-read the authoritative selection after any ambiguous write; the reader reviews again.
      refresh();
    } finally {
      if (!controller.signal.aborted) {
        mutation.current = null;
        setBusy(false);
      }
    }
  }, [approval, refresh, selection]);

  const activateNow = useCallback(async (release: ThemeRelease): Promise<boolean> => {
    if (mutation.current) return false;
    const controller = new AbortController();
    mutation.current = controller;
    setBusy(true);
    setNotice(undefined);
    setWriteProblem("");
    try {
      const current = selection ?? await loadSelection(controller.signal);
      const saved = await activateRelease(release, current.generation, controller.signal);
      if (controller.signal.aborted) return false;
      setSelection(saved);
      setApproval(undefined);
      setNotice("Theme release activated.");
      return true;
    } catch (error) {
      if (controller.signal.aborted) return false;
      if (error instanceof APIError && error.status === 412) {
        setNotice("The theme selection changed. Review the updated releases before applying a change.");
      } else setWriteProblem(errorText(error));
      refresh();
      return false;
    } finally {
      if (!controller.signal.aborted) {
        mutation.current = null;
        setBusy(false);
      }
    }
  }, [refresh, selection]);

  return {selection, readProblem, writeProblem, notice, approval, busy, canRollback: !!selection && String(selection.generation) !== "0",
    refresh, review, cancel, apply, activateNow, dismissNotice};
}
