// The poster image and the subtitles of an MP4. They belong to the file version, so every page
// that plays it shows them.
import {useEffect, useId, useRef, useState} from "react";
import type {FormEvent} from "react";
import {APIError, errorText} from "../../api";
import type {MediaVersion, Session} from "../../api";
import {useMessages} from "../../desk-language";
import {MediaField} from "../../media-field";
import {readVersions, readVideoCompanions, saveVideoCompanions, setRendition, uploadMediaFile} from "./media-api";
import type {VideoCompanions} from "./media-api";
import {mediaMessages} from "./media-messages";
import {subtitlesFor, withLocale} from "./video-subtitles";

export interface VideoPreview {
  versionID: string;
  draft: VideoCompanions;
  uploads: Record<string, File>;
}

const empty: VideoCompanions = {revision: "", poster_version_id: null, subtitles: []};

export function VideoCompanionsEditor({versionID, session, locale, onDirty, onPreview}: {
  onPreview: (preview?: VideoPreview) => void;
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
  const [uploads, setUploads] = useState<Record<string, File>>({});
  useEffect(() => {
    onPreview({versionID, draft, uploads});
    return () => onPreview();
  }, [versionID, draft, uploads, onPreview]);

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

  const remaining = 32 - draft.subtitles.length;
  const repeated = new Set(draft.subtitles.map(track => (track.kind ?? "subtitles") + "/" + track.locale.trim().toLowerCase())).size !== draft.subtitles.length;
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
    if (chosen.length > remaining) {
      setProblem(t("Tracks remaining: {count}", {count: remaining}));
      return;
    }
    for (const file of chosen) {
      const version = await uploadMediaFile(file);
      know([version]);
      setUploads(previous => ({...previous, [version.version_id]: file}));
      setDraft(previous => ({...previous, subtitles: [...previous.subtitles, subtitlesFor(version, locale)]}));
    }
  });
  const poster = draft.poster_version_id ?? "";
  const needsApproval = !!poster && !files[poster]?.inline_rendition;
  const approve = () => act(async () => {
    await setRendition(poster, "inline", true);
    know([{...files[poster], inline_rendition: true}]);
  });
  const blocked = busy || !dirty || repeated || (needsApproval && poster !== saved?.poster_version_id);
  const save = (event: FormEvent) => {
    event.preventDefault();
    if (blocked) return;
    void act(async () => {
      try {
        const result = await saveVideoCompanions(versionID, draft);
        setSaved(result); setDraft(result);
        setUploads({});
      } catch (error) {
        if (error instanceof APIError && error.status === 409) {
          setProblem(t("Another editor changed the poster or subtitles. Copy your changes before reloading."));
          return;
        }
        throw error;
      }
      setMessage(t("Poster and subtitles saved."));
    });
  };

  return <form className="ps-media-texts ps-media-companions" aria-labelledby={id + "-title"} onSubmit={save}>
    <h3 id={id + "-title"}>{t("Poster and subtitles")}</h3>
    <p className="ps-muted">{t("Every page that plays this video shows them. Saving publishes these files with the video.")}</p>
    {!saved && busy && <p role="status">{t("Loading media file…")}</p>}
    {saved && <>
      <MediaField label={t("Poster")} kind="image" value={poster} summary={poster ? {media: files[poster], label: files[poster]?.name ?? poster} : undefined}
        required={false} disabled={busy} session={session} loading={busy} loadFailed={false} onChange={value => void choosePoster(value)}/>
      {needsApproval && <div>
        <p>{t("This poster is hidden from visitors. Approval immediately makes the image available across the site, even if saving subtitles fails.")}</p>
        <button type="button" className="rc-button" disabled={busy} onClick={() => void approve()}>{t("Approve inline image")}</button>
      </div>}
      {draft.subtitles.length > 0 && <ul className="ps-media-versions" aria-label={t("Subtitles")}>
        {draft.subtitles.map((track, index) => {
          const name = files[track.version_id]?.name ?? track.version_id;
          const replace = (next: typeof track) => change({subtitles: draft.subtitles.map((entry, at) => at === index ? next : entry)});
          return <li key={track.version_id + index}>
            <strong><bdi>{name}</bdi></strong>
            <span className="ps-media-row">
              <label>{t("Language")} <input value={track.locale} required maxLength={35} size={6} spellCheck={false} dir="ltr" disabled={busy}
                onChange={event => replace(withLocale(track, event.target.value.trim()))}/></label>
              <label>{t("Track type")} <select disabled={busy} value={track.kind ?? "subtitles"}
                onChange={event => replace({...track, kind: event.target.value === "captions" ? "captions" : "subtitles"})}>
                <option value="subtitles">{t("Subtitles")}</option>
                <option value="captions">{t("Captions")}</option>
              </select></label>
              <label>{t("Name in the player")} <input value={track.label} required maxLength={100} size={14} disabled={busy}
                onChange={event => replace({...track, label: event.target.value})}/></label>
              <button type="button" className="rc-button" disabled={busy} aria-label={t("Remove {name}", {name})}
                onClick={() => change({subtitles: draft.subtitles.filter((_, at) => at !== index)})}>×</button>
            </span>
          </li>;
        })}
      </ul>}
      {repeated && <p role="alert">{t("Use each language only once per track type.")}</p>}
      <div className="ps-media-row">
        <span>{t("Tracks remaining: {count}", {count: remaining})}</span>
        <input ref={upload} type="file" hidden multiple accept=".vtt,text/vtt" aria-label={t("Add subtitles (WebVTT)")} onChange={event => {
          const chosen = [...(event.target.files ?? [])];
          event.target.value = "";
          if (chosen.length) void addSubtitles(chosen);
        }}/>
        <button type="button" className="rc-button" disabled={busy || remaining === 0} onClick={() => upload.current?.click()}>{t("Add subtitles (WebVTT)")}</button>
        <button type="submit" className="rc-button rc-button-primary" disabled={blocked}>{t("Save poster and subtitles")}</button>
        {message && <span role="status">{message}</span>}
      </div>
    </>}
    {problem && <p role="alert"><span lang="en">{problem}</span></p>}
    {!saved && !busy && <button type="button" className="rc-button" onClick={() => setAttempt(value => value + 1)}>{t("Retry")}</button>}
  </form>;
}
