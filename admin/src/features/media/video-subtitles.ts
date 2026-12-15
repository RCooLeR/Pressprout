// What an uploaded subtitle file probably is: its language from the file name (film.uk.vtt,
// film-en-GB.vtt) and that language's own name for the player's menu. Both stay editable.
import type {VideoSubtitles} from "./media-api";

/** A language's own name: "Українська" for "uk". Empty for an unknown tag. */
export function ownLanguageName(tag: string) {
  try {
    const name = new Intl.DisplayNames([tag], {type: "language", fallback: "none"}).of(tag) ?? "";
    return name.charAt(0).toLocaleUpperCase(tag) + name.slice(1);
  } catch {
    return "";
  }
}

/** The language a file name ends with, or the fallback. */
export function subtitleLocale(name: string, fallback: string) {
  const parts = (/(?:^|[._ -])([a-z]{2,3}(?:-[a-z0-9]{2,8})*)\.vtt$/i.exec(name)?.[1] ?? "").split("-");
  for (let length = parts.length; length > 0 && parts[0]; length--) {
    try {
      const [tag] = Intl.getCanonicalLocales(parts.slice(0, length).join("-"));
      if (ownLanguageName(tag)) return tag;
    } catch { /* Not a language tag, such as "uk-v2": try without the last part. */ }
  }
  return fallback;
}

export function subtitlesFor(version: {version_id: string; name: string}, fallback: string): VideoSubtitles {
  const locale = subtitleLocale(version.name, fallback);
  return {version_id: version.version_id, locale, label: ownLanguageName(locale)};
}

/** The entry in another language; a label that was only the old language's name follows it. */
export function withLocale(track: VideoSubtitles, locale: string): VideoSubtitles {
  return {...track, locale, label: !track.label || track.label === ownLanguageName(track.locale) ? ownLanguageName(locale) : track.label};
}
