// Asks before an article goes live without pictures that visitors cannot see yet. An upload stays
// private until somebody releases its public copy, so the desk offers to do that here instead of
// leaving a gap on the page. Publishing without the pictures stays possible.
import {useCallback, useEffect, useRef, useState} from "react";
import {api, errorText} from "../../api";
import type {UnpreparedPicture} from "../../api";
import {useMessages} from "../../desk-language";
import {ConfirmDialog} from "../content/ui/confirm-dialog";
import {unpreparedPicturesMessages} from "./unprepared-pictures-messages";

/** The person chose not to publish. It is not a failure, so callers show no problem for it. */
export class PublicationCanceled extends Error {}

export async function readUnpreparedPictures(contentID: string, revision: number, signal?: AbortSignal): Promise<UnpreparedPicture[]> {
  const page = await api<{items: UnpreparedPicture[]}>(`/content/${contentID}/revisions/${revision}/unprepared-pictures`, "GET", undefined, undefined, signal);
  return page.items;
}

function prepare(picture: UnpreparedPicture) {
  const kind = picture.placement === "cover" ? "featured-rendition" : "inline-rendition";
  return api(`/media/versions/${picture.version_id}/${kind}`, "PUT", {enabled: true});
}

function UnpreparedPicturesDialog({pictures, onDecide}: {pictures: UnpreparedPicture[]; onDecide: (publish: boolean) => void}) {
  const t = useMessages(unpreparedPicturesMessages);
  const [missing, setMissing] = useState(pictures);
  const [busy, setBusy] = useState(false);
  const [problem, setProblem] = useState<{name: string; detail: string}>();
  const name = (picture: UnpreparedPicture) => picture.name || t("Picture without a visible name");
  const preparable = missing.filter(picture => picture.can_prepare);
  const prepareAll = async () => {
    setBusy(true); setProblem(undefined);
    let left = missing;
    for (const picture of preparable) {
      try {
        await prepare(picture);
        left = left.filter(item => item !== picture);
        setMissing(left);
      } catch (error) {
        setProblem({name: name(picture), detail: errorText(error)});
        setBusy(false);
        return;
      }
    }
    onDecide(true);
  };
  return <ConfirmDialog title={t("Some pictures are not ready for visitors")} cancelLabel={t("Cancel")} onCancel={() => onDecide(false)}
    confirmLabel={t(preparable.length ? "Prepare and continue" : "Continue without them")} busy={busy} busyLabel={t("Preparing…")}
    onConfirm={() => { if (preparable.length) void prepareAll(); else onDecide(true); }}>
    <p>{t("Visitors will not see these pictures until somebody prepares them for the public site:")}</p>
    <ul>{missing.map(picture => <li key={`${picture.placement}:${picture.version_id}`}>
      <bdi>{name(picture)}</bdi> — {t(picture.placement === "cover" ? "Featured image" : "Picture in the article")}
    </li>)}</ul>
    {preparable.length < missing.length && <p>{t("Your account cannot prepare all of them. Ask somebody with media rights.")}</p>}
    {problem && <p role="alert">{t("Could not prepare “{name}”.").replace("{name}", () => problem.name)} <span lang="en">{problem.detail}</span></p>}
    {preparable.length > 0 && <button type="button" className="rc-button" disabled={busy} onClick={() => onDecide(true)}>{t("Continue without them")}</button>}
  </ConfirmDialog>;
}

/**
 * check resolves when the revision may go live: every picture is ready, was prepared now, or the
 * person continues without it. It rejects with PublicationCanceled when they cancel. checkAll asks
 * once for several articles. Render dialog.
 */
export function useUnpreparedPictures() {
  const [question, setQuestion] = useState<{pictures: UnpreparedPicture[]; decide: (publish: boolean) => void}>();
  const waiting = useRef<(publish: boolean) => void>(undefined);
  useEffect(() => () => waiting.current?.(false), []);
  const checkAll = useCallback(async (articles: readonly {contentID: string; revision: number}[]) => {
    const found = new Map<string, UnpreparedPicture>();
    for (const {contentID, revision} of articles) {
      for (const picture of await readUnpreparedPictures(contentID, revision)) found.set(`${picture.placement}:${picture.version_id}`, picture);
    }
    const pictures = [...found.values()];
    if (!pictures.length) return;
    const publish = await new Promise<boolean>(resolve => {
      waiting.current = resolve;
      setQuestion({pictures, decide: resolve});
    });
    waiting.current = undefined;
    setQuestion(undefined);
    if (!publish) throw new PublicationCanceled();
  }, []);
  const check = useCallback((contentID: string, revision: number) => checkAll([{contentID, revision}]), [checkAll]);
  return {check, checkAll, dialog: question && <UnpreparedPicturesDialog pictures={question.pictures} onDecide={question.decide}/>};
}

/** Tells the author of a private preview which of its pictures visitors would not see. */
export function UnpreparedPicturesNote({contentID, revision}: {contentID: string; revision: number}) {
  const t = useMessages(unpreparedPicturesMessages);
  const [pictures, setPictures] = useState<UnpreparedPicture[]>([]);
  useEffect(() => {
    const controller = new AbortController();
    setPictures([]);
    // The preview itself works without this note, so a failed read leaves it out.
    readUnpreparedPictures(contentID, revision, controller.signal).then(items => { if (!controller.signal.aborted) setPictures(items); }, () => undefined);
    return () => controller.abort();
  }, [contentID, revision]);
  if (!pictures.length) return null;
  const names = [...new Set(pictures.map(picture => picture.name || t("Picture without a visible name")))].join(", ");
  return <p className="ps-notice" role="status">{t("Visitors do not see these pictures yet: {names}.").replace("{names}", () => names)}</p>;
}
