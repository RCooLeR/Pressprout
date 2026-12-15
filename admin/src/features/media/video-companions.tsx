// The poster image and the subtitles of an MP4. They belong to the file version, so every page
// that plays it shows them. Saving approves the poster as a public inline image when needed,
// because the player shows that rendition and never the original picture.
import {useEffect, useId, useRef, useState} from "react";
import type {FormEvent} from "react";
import {errorText} from "../../api";
import type {MediaVersion, Session} from "../../api";
import {useMessages} from "../../desk-language";
import {MediaField} from "../../media-field";
import {readVersions, readVideoCompanions, saveVideoCompanions, setRendition, uploadMediaFile} from "./media-api";
import type {VideoCompanions} from "./media-api";
import {mediaMessages} from "./media-messages";
import {subtitlesFor, withLocale} from "./video-subtitles";

const empty: VideoCompanions = {poster_version_id: null, subtitles: []};

export function VideoCompanionsEditor({versionID, session, locale, onDirty}: {
  versionID: string; session: Session;
  /** The language a new subtitle file gets when its name does not tell one. */
  locale: string;
  onDirty: (dirty: boolean) => void;
}) {
  const t = useMessages(mediaMessages);
  const id = useId();
  const [saved, setSaved] = useState<VideoCompanions>();
  const [draft, setDraft] = useState(empty);
  const [files, setFiles] = useState<Record<string, MediaVersion>>({});
  const [busy, setBusy] = useState(true);
  const [problem, setProblem] = useState("");
  const [message, setMessage] = useState("");
  const [attempt, setAttempt] = useState(0);
  const upload = useRef<HTMLInputElement>(null);

  const know = (versions: MediaVersion[]) => setFiles(previous => ({...previous, ...Object.fromEntries(versions.map(version => [version.version_id, version]))}));

  useEffect(() => {
    const request = new AbortController();
    setBusy(true); setProblem("");
    (async () => {
      const companions = await readVideoCompanions(versionID, request.signal);
      const ids = [companions.poster_version_id, ...companions.subtitles.map(track => track.version_id)].filter(value => !!value) as string[];
      if (ids.length) know(await readVersions([...new Set(ids)], request.signal));
      setSaved(companions); setDraft(companions);
    })().catch(error => {
      if (!request.signal.aborted) setProblem(errorText(error));
    }).finally(() => {
      if (!request.signal.aborted) setBusy(false);
    });
    return () => request.abort();
  }, [versionID, attempt]);

  const dirty = !!saved && JSON.stringify(saved) !== JSON.stringify(draft);
  useEffect(() => {
    onDirty(dirty);
    return () => onDirty(false);
  }, [dirty]);

  const repeated = new Set(draft.subtitles.map(track => track.locale.trim().toLowerCase())).size !== draft.subtitles.length;
  const change = (next: Partial<VideoCompanions>) => { setDraft(previous => ({...previous, ...next})); setMessage(""); };

  async function act(run: () => Promise<void>) {
    setBusy(true); setProblem(""); setMessage("");
    try { await run(); } catch (error) { setProblem(errorText(error)); } finally { setBusy(false); }
  }
  const choosePoster = (poster?: string) => act(async () => {
    if (poster && !files[poster]) know(await readVersions([poster]));
    change({poster_version_id: poster ?? null});
  });
  const addSubtitles = (chosen: File[]) => act(async () => {
    for (const file of chosen) {
      const version = await uploadMediaFile(file);
      know([version]);
      setDraft(previous => ({...previous, subtitles: [...previous.subtitles, subtitlesFor(version, locale)]}));
    }
  });
  const save = (event: FormEvent) => {
    event.preventDefault();
    if (!dirty || busy || repeated) return;
    void act(async () => {
      const poster = draft.poster_version_id;
      if (poster && !files[poster]?.inline_rendition) {
        await setRendition(poster, "inline", true);
        if (files[poster]) know([{...files[poster], inline_rendition: true}]);
      }
      const result = await saveVideoCompanions(versionID, draft);
      setSaved(result); setDraft(result);
      setMessage(t("Poster and subtitles saved."));
    });
  };

  const poster = draft.poster_version_id ?? "";
  return <form className="ps-media-texts ps-media-companions" aria-labelledby={id + "-title"} onSubmit={save}>
    <h3 id={id + "-title"}>{t("Poster and subtitles")}</h3>
    <p className="ps-muted">{t("Every page that plays this video shows them. Saving publishes these files with the video.")}</p>
    {!saved && busy && <p role="status">{t("Loading media file…")}</p>}
    {saved && <>
      <MediaField label={t("Poster")} kind="image" value={poster} summary={poster ? {media: files[poster], label: files[poster]?.name ?? poster} : undefined}
        required={false} disabled={busy} session={session} loading={busy} loadFailed={false} onChange={value => void choosePoster(value)}/>
      {draft.subtitles.length > 0 && <ul className="ps-media-versions" aria-label={t("Subtitles")}>
        {draft.subtitles.map((track, index) => {
          const name = files[track.version_id]?.name ?? track.version_id;
          const replace = (next: typeof track) => change({subtitles: draft.subtitles.map((entry, at) => at === index ? next : entry)});
          return <li key={track.version_id + index}>
            <strong><bdi>{name}</bdi></strong>
            <span className="ps-media-row">
              <label>{t("Language")} <input value={track.locale} required maxLength={35} size={6} spellCheck={false} dir="ltr" disabled={busy}
                onChange={event => replace(withLocale(track, event.target.value.trim()))}/></label>
              <label>{t("Name in the player")} <input value={track.label} required maxLength={100} size={14} disabled={busy}
                onChange={event => replace({...track, label: event.target.value})}/></label>
              <button type="button" className="rc-button" disabled={busy} aria-label={t("Remove {name}", {name})}
                onClick={() => change({subtitles: draft.subtitles.filter((_, at) => at !== index)})}>×</button>
            </span>
          </li>;
        })}
      </ul>}
      {repeated && <p role="alert">{t("Use each language only once.")}</p>}
      <div className="ps-media-row">
        <input ref={upload} type="file" hidden multiple accept=".vtt,text/vtt" aria-label={t("Add subtitles (WebVTT)")} onChange={event => {
          const chosen = [...(event.target.files ?? [])];
          event.target.value = "";
          if (chosen.length) void addSubtitles(chosen);
        }}/>
        <button type="button" className="rc-button" disabled={busy} onClick={() => upload.current?.click()}>{t("Add subtitles (WebVTT)")}</button>
        <button type="submit" className="rc-button rc-button-primary" disabled={busy || !dirty || repeated}>{t("Save poster and subtitles")}</button>
        {message && <span role="status">{message}</span>}
      </div>
    </>}
    {problem && <p role="alert"><span lang="en">{problem}</span></p>}
    {!saved && !busy && <button type="button" className="rc-button" onClick={() => setAttempt(value => value + 1)}>{t("Retry")}</button>}
  </form>;
}
