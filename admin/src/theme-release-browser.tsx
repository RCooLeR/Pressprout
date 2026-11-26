import {useEffect, useId, useState} from "react";
import {api, errorText} from "./api";
import type {ThemeRelease} from "./api";
import {useMessages} from "./desk-language";
import {themeMessages} from "./theme-messages";

const releasesPath = "/themes/releases";

function releaseKey({id, version, digest}: ThemeRelease) {
  return JSON.stringify([id, version, digest]);
}

export function ThemeReleaseIdentity({release}: {release: ThemeRelease}) {
  const t = useMessages(themeMessages);
  return <div className="ps-theme-identity">
    <div><code>{release.id}</code> <code>{release.version}</code></div>
    <div className="ps-muted">{t("Theme release digest")} <code>{release.digest}</code></div>
  </div>;
}

export function ThemeReleaseBrowser({disabled, selected, choose, actionLabel = "Choose {id} {version}", unavailable, hasDesign, openDesign}: {
  disabled: boolean;
  selected: (release: ThemeRelease) => boolean;
  choose: (release: ThemeRelease) => void;
  actionLabel?: "Review activation of {id} {version}" | "Choose {id} {version}";
  unavailable?: (release: ThemeRelease) => boolean;
  hasDesign?: (release: ThemeRelease) => boolean;
  openDesign?: (release: ThemeRelease) => void;
}) {
  const t = useMessages(themeMessages);
  const heading = useId();
  const [request, setRequest] = useState({after:""});
  const [items, setItems] = useState<ThemeRelease[]>([]);
  const [next, setNext] = useState("");
  const [loading, setLoading] = useState(true);
  const [problem, setProblem] = useState("");
  useEffect(() => {
    const controller = new AbortController();
    const query = new URLSearchParams({limit:"25"});
    if (request.after) query.set("after", request.after);
    setLoading(true);
    setProblem("");
    void api<{items: ThemeRelease[]; next?: string}>(`${releasesPath}?${query}`, "GET", undefined, undefined, controller.signal).then(result => {
      if (controller.signal.aborted) return;
      setItems(previous => request.after ? [...new Map([...previous, ...result.items].map(release => [releaseKey(release), release])).values()] : result.items);
      setNext(result.next ?? "");
    }).catch(error => {
      if (!controller.signal.aborted) setProblem(errorText(error));
    }).finally(() => {
      if (!controller.signal.aborted) setLoading(false);
    });
    return () => controller.abort();
  }, [request]);

  return <section aria-labelledby={heading} className="ps-theme-releases">
    <h3 id={heading}>{t("Installed theme releases")}</h3>
    {loading && <p role="status">{t("Loading theme releases…")}</p>}
    {problem && <>
      <p role="alert">{t("Could not load installed theme releases.")} <span lang="en">{problem}</span></p>
      <button type="button" disabled={disabled || loading} onClick={() => setRequest({...request})}>{t("Retry loading theme releases")}</button>
    </>}
    {!loading && !problem && !items.length && <p role="status">{t("No theme releases are installed.")}</p>}
    {items.length > 0 && <ul className="ps-list">{items.map(release => <li key={releaseKey(release)}>
      <ThemeReleaseIdentity release={release}/>
      <button type="button" disabled={disabled || unavailable?.(release)} aria-pressed={selected(release)}
        onClick={() => choose(release)}>{t(actionLabel, {id:release.id, version:release.version})}</button>
      {hasDesign?.(release) && <button type="button" disabled={disabled} onClick={()=>openDesign?.(release)}>
        {t("Edit design from {version}",{version:release.version})}</button>}
    </li>)}</ul>}
    {next && !problem && <button type="button" disabled={disabled || loading}
      onClick={() => setRequest({after:next})}>{t("Load more theme releases")}</button>}
  </section>;
}
