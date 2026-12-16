import {useDeskLanguage, useMessages} from "./desk-language";
import {defineMessages} from "./desk-language-packs";
import {useEffect, useRef, useState} from "react";
import {isFreshRecovery, loadRecoveryCopies, newRecoveryID, removeRecoveryCopies, writeRecoveryCopy} from "./draft-recovery-store";
import type {RecoveryCopy} from "./draft-recovery-store";
import {formatDeskDateTime} from "./desk-time";

const messages = defineMessages("draft-recovery", [
  "Recover unsaved edits",
  "These copies are stored in this browser for seven days. Recover a copy to review it in the editor.",
  "The server version has changed since this copy was made.",
  "Recover edits",
  "Discard copy"
]);

type Snapshot = Omit<RecoveryCopy, "id" | "account" | "scope" | "saved" | "bytes">;

export function useDraftRecovery(account: string, scope: string, snapshot: Snapshot | undefined) {
  const [instance] = useState(newRecoveryID);
  const id = account + "/" + scope + "/" + instance;
  const [loaded, setLoaded] = useState<{id: string; epoch: string | undefined; copies: RecoveryCopy[]}>();
  const [unavailable, setUnavailable] = useState("");
  const latest = useRef<Omit<RecoveryCopy, "bytes"> | undefined>(undefined);
  const queue = useRef(Promise.resolve());
  const generation = useRef(0);
  const recovered = useRef<NonNullable<RecoveryCopy["ancestors"]>>([]);

  useEffect(() => {
    if (!account || !scope) return;
    let active = true;
    void loadRecoveryCopies(account, scope).then(({epoch, copies}) => {
      if (active) setLoaded({id, epoch, copies: copies.filter(copy => copy.id !== id)});
    }).catch(() => {
      if (active) setUnavailable(id);
    });
    return () => { active = false; };
  }, [account, scope, id]);

  function enqueue(work: () => Promise<unknown>) {
    queue.current = queue.current.then(async () => { await work(); }).catch(() => setUnavailable(id));
  }

  useEffect(() => {
    if (!account || !scope || loaded?.id !== id) return;
    const prior = latest.current;
    const saved = Math.max(Date.now(), prior?.id === id ? prior.saved + 1 : 0);
    latest.current = snapshot && {...snapshot, id, account, scope, saved, ancestors:recovered.current};
    if (!latest.current) {
      if (prior?.id === id) enqueue(() => removeRecoveryCopies(account, [{id}]));
      return;
    }
    const current = generation.current;
    const flush = () => {
      const edits = latest.current;
      if (!edits || edits.id !== id) return;
      enqueue(async () => {
        if (generation.current !== current || latest.current !== edits) return;
        if (await writeRecoveryCopy(edits, loaded.epoch)) setUnavailable(previous => previous === id ? "" : previous);
        else setUnavailable(id);
      });
    };
    // Checkpoint while editing. A tab going into the background also flushes
    // its latest in-memory state without relying on an unload-only write.
    flush();
    window.addEventListener("pagehide", flush);
    return () => window.removeEventListener("pagehide", flush);
  }, [account, scope, id, loaded?.id, loaded?.epoch, snapshot]);

  const discard = (copyID: string) => {
    const discarded = loaded?.copies.find(copy => copy.id === copyID);
    if (!discarded) return;
    enqueue(async () => {
      await removeRecoveryCopies(account, [discarded]);
      const current = await loadRecoveryCopies(account, scope);
      setLoaded(previous => previous?.id === id && previous.epoch === current.epoch
        ? {...previous, copies: current.copies.filter(copy => copy.id !== id && !recovered.current.some(parent => parent.id === copy.id && parent.saved === copy.saved))} : previous);
    });
  };
  const markRecovered = ({id: copyID, saved, ancestors = []}: RecoveryCopy) => {
    recovered.current = [{id:copyID, saved}, ...ancestors.filter(parent =>
      parent.id.startsWith(account + "/" + scope + "/") && Number.isFinite(parent.saved))];
    setLoaded(previous => previous?.id === id ? {...previous, copies: previous.copies.filter(copy => copy.id !== copyID)} : previous);
  };
  const currentCopy = async (copyID: string) => {
    const current = await loadRecoveryCopies(account, scope);
    if (loaded?.id !== id || current.epoch !== loaded.epoch) {
      setLoaded(undefined);
      return;
    }
    const copy = current.copies.find(copy => copy.id === copyID);
    if (!copy) setLoaded(previous => previous?.id === id ? {...previous, copies: previous.copies.filter(entry => entry.id !== copyID)} : previous);
    return copy;
  };
  const clearSaved = () => {
    if (!account || !scope) return;
    generation.current++;
    latest.current = undefined;
    // A tab may have continued editing the recovered copy since selection.
    const targets = [{id}, ...recovered.current];
    recovered.current = [];
    enqueue(() => removeRecoveryCopies(account, targets));
  };
  return {copies: loaded?.id === id ? loaded.copies.filter(isFreshRecovery) : [], unavailable: unavailable === id,
    discard, currentCopy, markRecovered, clearSaved};
}

export function DraftRecovery({copies, version, blocked, onRecover, onDiscard}: {
  copies: RecoveryCopy[]; version: string; blocked: boolean;
  onRecover: (copy: RecoveryCopy) => void; onDiscard: (copyID: string) => void;
}) {
  const t = useMessages(messages);
  const {locale} = useDeskLanguage();
  if (!copies.length) return null;
  return <section className="ps-notice" aria-labelledby="draft-recovery">
    <h2 id="draft-recovery">{t("Recover unsaved edits")}</h2>
    <p>{t("These copies are stored in this browser for seven days. Recover a copy to review it in the editor.")}</p>
    <ul>{copies.map(copy => <li key={copy.id}>
      <span>{copy.locale && `${copy.locale} · `}<time dateTime={new Date(copy.saved).toISOString()}>{formatDeskDateTime(copy.saved, locale)}</time></span>
      {copy.version !== version && <p>{t("The server version has changed since this copy was made.")}</p>}
      <div className="ps-actions">
        <button type="button" disabled={blocked} onClick={() => onRecover(copy)}>{t("Recover edits")}</button>
        <button type="button" disabled={blocked} onClick={() => onDiscard(copy.id)}>{t("Discard copy")}</button>
      </div>
    </li>)}</ul>
  </section>;
}
