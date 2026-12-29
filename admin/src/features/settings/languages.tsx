import {useEffect, useId, useState} from "react";
import {FormActions, FormTable, FormTableRow, Notice, PostBox, ScreenHeader} from "@rcooler/react-admin";
import {api, APIError, can, errorText} from "../../api";
import type {GardenSummary, Session} from "../../api";
import {useDeskLanguage, useMessages} from "../../desk-language";
import {languageName} from "../../desk-language-packs";
import {useAdminPatternLabels} from "../../desk/admin-pattern-labels";
import {deskHref} from "../../desk/router";
import {gardensMessages} from "./gardens-messages";
import {operationsMessages} from "./operations-messages";
import {validAddressCode} from "./permalinks";
import {profileChange, profileFields, profileLengthValid, profileTextValid} from "./settings-api";
import type {ReadingReceipt} from "./settings-api";
import {settingsMessages} from "./settings-messages";

interface OperationalPayload {
  trusted_proxies: string;
  client_ip_header: string;
  news_publication_name: string;
  search_fallback_locale: string;
  content_fallback_locale: string;
  trace_every: number;
  trace_retention_minutes: number;
  backup_allow_download: boolean;
  maintenance_mode?: boolean;
  maintenance_message?: string;
  public_content_security_policy?: string;
  version: number;
}

interface OperationalResponse {
  settings: OperationalPayload;
}

interface LocaleDraft {
  locale: string;
  address_code?: string;
  former_address_codes?: string[];
  content_id?: string;
  posts_page_id?: string;
  site_title: string;
  tagline: string;
}

interface LanguagesDraft {
  default_locale: string;
  locales: LocaleDraft[];
}

const cleanCode = (code?: string) => (code ?? "").trim().toLowerCase() || undefined;
const defaultLocaleLimit = 64;

function toLanguagesDraft(receipt: ReadingReceipt): LanguagesDraft {
  return {
    default_locale: receipt.default_locale,
    locales: receipt.locales.map(entry => ({
      locale: entry.locale,
      address_code: entry.locale === receipt.default_locale ? undefined : cleanCode(entry.address_code),
      former_address_codes: entry.former_address_codes?.length ? [...entry.former_address_codes] : undefined,
      content_id: entry.content_id,
      posts_page_id: entry.posts_page_id,
      site_title: entry.site_title ?? "",
      tagline: entry.tagline ?? "",
    })),
  };
}

function fingerprintLanguages(draft: LanguagesDraft): string {
  return JSON.stringify({
    default_locale: draft.default_locale,
    locales: draft.locales
      .map(l => ({
        locale: l.locale,
        address_code: l.locale === draft.default_locale ? undefined : cleanCode(l.address_code),
        site_title: l.site_title,
        tagline: l.tagline,
      }))
      .sort((a, b) => a.locale.localeCompare(b.locale)),
  });
}

function codeError(draft: LanguagesDraft, row: LocaleDraft): string | undefined {
  if (row.locale === draft.default_locale) return undefined;
  const code = cleanCode(row.address_code);
  if (!code) return undefined;
  if (!validAddressCode(code)) return "Use lowercase letters, digits, and single hyphens (1 to 32 characters).";
  for (const other of draft.locales) {
    if (other.locale === row.locale) continue;
    if (other.locale.toLowerCase() === code || cleanCode(other.address_code) === code) {
      return "This address code is already used by another language.";
    }
  }
  return undefined;
}

// Settings › Languages: consolidates configured languages, default language, URL address codes,
// per-language site titles & taglines, and site-wide content/search fallback languages in one place.
export function LanguagesSettings({session, garden, onDirty, onBusy, refreshSession}: {
  session: Session;
  garden?: GardenSummary;
  onDirty: (dirty: boolean) => void;
  onBusy: (busy: boolean) => void;
  refreshSession?: () => Promise<void>;
}) {
  const t = useMessages(settingsMessages);
  const to = useMessages(operationsMessages);
  const tg = useMessages(gardensMessages);
  const {locale} = useDeskLanguage();
  const labels = useAdminPatternLabels();
  const radioName = useId();
  const isSubGarden = Boolean(garden && !garden.main);
  const gardenKey = isSubGarden && garden ? garden.key : "";
  const readingEndpoint = gardenKey ? `/site/reading?garden=${encodeURIComponent(gardenKey)}` : "/site/reading";
  const showFallbacks = can(session, "settings") && !isSubGarden;
  const localeLimit = session.limits?.max_site_locales ?? defaultLocaleLimit;

  const [saved, setSaved] = useState<ReadingReceipt>();
  const [draft, setDraft] = useState<LanguagesDraft>();
  const [opsSaved, setOpsSaved] = useState<OperationalPayload>();
  const [contentFallback, setContentFallback] = useState("");
  const [searchFallback, setSearchFallback] = useState("");
  const [tag, setTag] = useState("");
  const [tagProblem, setTagProblem] = useState("");
  const [attempt, setAttempt] = useState(0);
  const [loading, setLoading] = useState(true);
  const [pending, setPending] = useState(false);
  const [conflict, setConflict] = useState(false);
  const [notice, setNotice] = useState<{tone: "success" | "error"; text: string}>();

  useEffect(() => {
    const controller = new AbortController();
    setLoading(true);
    setConflict(false);
    const readingReq = api<ReadingReceipt>(readingEndpoint, "GET", undefined, undefined, controller.signal);
    const opsReq = showFallbacks
      ? api<OperationalResponse>("/settings/operations", "GET", undefined, undefined, controller.signal).catch(() => undefined)
      : Promise.resolve(undefined);
    Promise.all([readingReq, opsReq]).then(([reading, ops]) => {
      if (controller.signal.aborted) return;
      setSaved(reading);
      setDraft(toLanguagesDraft(reading));
      if (ops?.settings) {
        setOpsSaved(ops.settings);
        setContentFallback(ops.settings.content_fallback_locale ?? "");
        setSearchFallback(ops.settings.search_fallback_locale ?? "");
      }
      setLoading(false);
    }).catch(error => {
      if (!controller.signal.aborted) {
        setNotice({tone: "error", text: errorText(error)});
        setLoading(false);
      }
    });
    return () => controller.abort();
  }, [readingEndpoint, showFallbacks, attempt]);

  const readingDirty = Boolean(saved && draft && fingerprintLanguages(draft) !== fingerprintLanguages(toLanguagesDraft(saved)));
  const opsDirty = Boolean(showFallbacks && opsSaved && (
    (opsSaved.content_fallback_locale ?? "") !== contentFallback ||
    (opsSaved.search_fallback_locale ?? "") !== searchFallback
  ));
  const dirty = readingDirty || opsDirty;

  useEffect(() => { onDirty(dirty); }, [dirty, onDirty]);
  useEffect(() => () => onDirty(false), [onDirty]);
  useEffect(() => { onBusy(pending); }, [pending, onBusy]);
  useEffect(() => () => onBusy(false), [onBusy]);

  const valid = Boolean(draft && draft.locales.length > 0 && draft.locales.every(row =>
    !codeError(draft, row) &&
    profileFields.every(field => profileLengthValid(row[field.key], field.limit) && profileTextValid(row[field.key])),
  ));

  const editLocale = (lang: string, patch: Partial<LocaleDraft>) => {
    setDraft(prev => prev && {
      ...prev,
      locales: prev.locales.map(row => row.locale === lang ? {...row, ...patch} : row),
    });
  };

  const addLanguage = () => {
    if (!draft || draft.locales.length >= localeLimit) return;
    let canonical = "";
    try {
      canonical = Intl.getCanonicalLocales(tag.trim())[0] ?? "";
    } catch {
      canonical = "";
    }
    if (!canonical || canonical.length > 35 || canonical === "und") {
      setTagProblem(t("Enter a supported language tag, such as en or uk."));
      return;
    }
    if (draft.locales.some(l => l.locale.toLowerCase() === canonical.toLowerCase())) {
      setTagProblem(t("This language is already configured."));
      return;
    }
    setTagProblem("");
    setTag("");
    setDraft({
      ...draft,
      locales: [...draft.locales, {locale: canonical, site_title: "", tagline: ""}],
    });
  };

  const removeLanguage = (lang: string) => {
    if (!draft || draft.locales.length <= 1) return;
    const remaining = draft.locales.filter(row => row.locale !== lang);
    const nextDefault = draft.default_locale === lang ? remaining[0].locale : draft.default_locale;
    setDraft({
      default_locale: nextDefault,
      locales: remaining.map(row => row.locale === nextDefault ? {...row, address_code: undefined} : row),
    });
  };

  const save = async () => {
    if (!draft || !saved || !dirty || !valid || pending || conflict) return;
    setPending(true);
    setNotice(undefined);
    try {
      if (readingDirty) {
        const savedByLocale = new Map(saved.locales.map(entry => [entry.locale, entry]));
        const receipt = await api<ReadingReceipt>(readingEndpoint, "PUT", {
          default_locale: draft.default_locale,
          locales: draft.locales.map(row => {
            const prior = savedByLocale.get(row.locale);
            const nextCode = row.locale === draft.default_locale ? "" : (cleanCode(row.address_code) ?? "");
            const priorCode = cleanCode(prior?.address_code) ?? "";
            return {
              locale: row.locale,
              address_code: nextCode === priorCode ? undefined : nextCode,
              content_id: prior?.content_id,
              site_title: profileChange(row.site_title, prior?.site_title),
              tagline: profileChange(row.tagline, prior?.tagline),
            };
          }),
        }, saved.version);
        setSaved(receipt);
        setDraft(toLanguagesDraft(receipt));
      }
      if (opsDirty && opsSaved) {
        const savedOps = await api<OperationalResponse>("/settings/operations", "PUT", {
          expected_version: opsSaved.version,
          trusted_proxies: opsSaved.trusted_proxies,
          client_ip_header: opsSaved.client_ip_header,
          news_publication_name: opsSaved.news_publication_name,
          search_fallback_locale: searchFallback,
          content_fallback_locale: contentFallback,
          trace_every: opsSaved.trace_every,
          trace_retention_minutes: opsSaved.trace_retention_minutes,
          backup_allow_download: opsSaved.backup_allow_download,
          maintenance_mode: Boolean(opsSaved.maintenance_mode),
          maintenance_message: opsSaved.maintenance_message ?? "",
          public_content_security_policy: opsSaved.public_content_security_policy ?? "",
        });
        setOpsSaved(savedOps.settings);
        setContentFallback(savedOps.settings.content_fallback_locale ?? "");
        setSearchFallback(savedOps.settings.search_fallback_locale ?? "");
      }
      setNotice({tone: "success", text: t("Settings saved.")});
      await refreshSession?.().catch(() => {});
    } catch (error) {
      if (error instanceof APIError && (error.status === 409 || error.status === 412)) setConflict(true);
      else setNotice({tone: "error", text: errorText(error)});
    } finally {
      setPending(false);
    }
  };

  const configuredLocales = draft?.locales.map(l => l.locale) ?? [];

  return <main id="main" className="ps-main ps-settings-screen" lang={locale}>
    <ScreenHeader title={t("Languages")}>
      <p className="ps-screen-lead">{t("Configure languages, default language, short URL address codes, site titles, taglines, and fallback languages.")}{" "}
        <a href={deskHref("settings/reading")}>{t("Choose homepages and posts pages in Reading settings.")}</a></p>
      {isSubGarden && garden && <Notice tone="info"><p>{tg("Viewing languages for garden: {name}", {name: garden.name})}</p></Notice>}
      {notice && <Notice tone={notice.tone} dismissLabel={labels.dismiss} onDismiss={() => setNotice(undefined)}>{notice.text}</Notice>}
      {conflict && <Notice tone="warning">
        <p>{t("These settings changed elsewhere. Your edits are still here.")}</p>
        <button type="button" className="rc-button" onClick={() => setAttempt(v => v + 1)}>{t("Retry")}</button>
      </Notice>}
    </ScreenHeader>
    {loading && !draft && <p role="status">{t("Loading settings…")}</p>}
    {draft && <form onSubmit={event => { event.preventDefault(); void save(); }}>
      <PostBox title={t("Configured languages")}>
        <FormTable>
          <FormTableRow group label={t("Default language")} disabled={pending}
            description={t("The default language is served at /. Every other language is served at /<code>/.")}>
            {() => draft.locales.map(row => <label className="ps-checkbox" key={row.locale} style={{marginRight: "1rem"}}>
              <input type="radio" name={radioName} value={row.locale} checked={draft.default_locale === row.locale}
                onChange={() => setDraft({
                  ...draft,
                  default_locale: row.locale,
                  locales: draft.locales.map(entry => entry.locale === row.locale ? {...entry, address_code: undefined} : entry),
                })}/>{" "}
              {languageName(row.locale)} (<code>{row.locale}</code>)
            </label>)}
          </FormTableRow>
          <FormTableRow group label={t("Languages & site profiles")}>
            {() => <div className="ps-reading-locales">
              {draft.locales.map(row => {
                const err = codeError(draft, row);
                const gardenBase = isSubGarden && garden?.full_address ? garden.full_address.replace(/\/+$/, "") : "";
                const served = row.locale === draft.default_locale
                  ? (gardenBase ? `${gardenBase}/` : "/")
                  : `${gardenBase}/${cleanCode(row.address_code) || row.locale}/`;
                return <div className="ps-reading-locale card" key={row.locale}>
                  <p className="ps-reading-locale-name">
                    <strong lang={row.locale}>{languageName(row.locale)}</strong> <code>{row.locale}</code>
                    {row.locale === draft.default_locale && <> · <span className="ps-badge">{t("Default")}</span></>}
                    <br/><span className="ps-muted">{served}</span>
                  </p>
                  {row.locale !== draft.default_locale && <div className="ps-reading-address-code">
                    <label>{t("URL address code")}
                      <input className="form-control" value={row.address_code ?? ""} placeholder={row.locale} maxLength={32} spellCheck={false}
                        disabled={pending} aria-invalid={!!err}
                        onChange={event => editLocale(row.locale, {address_code: event.target.value.trim().toLowerCase() || undefined})}/>
                    </label>
                    {err && <p role="alert">{err}</p>}
                    {!!row.former_address_codes?.length && <p className="ps-muted">{row.former_address_codes.map(c => `/${c}/`).join(", ")}</p>}
                  </div>}
                  <div className="ps-settings-profile">
                    {profileFields.map(field => {
                      const val = row[field.key];
                      const lenOk = profileLengthValid(val, field.limit);
                      const textOk = profileTextValid(val);
                      const ok = lenOk && textOk;
                      return <div className="ps-settings-field" key={field.key}>
                        <label>{t(field.label)}
                          <input className="form-control" type="text" value={val} lang={row.locale} disabled={pending} aria-invalid={!ok}
                            onChange={event => editLocale(row.locale, {[field.key]: event.target.value})}/>
                        </label>
                        {!ok && <p className="rc-form-error" role="status">
                          {lenOk && !textOk ? t("Enter text on one line or leave this field empty.") : t("Enter up to {limit} characters.", {limit: String(field.limit)})}
                        </p>}
                      </div>;
                    })}
                  </div>
                  <div>
                    <button type="button" className="rc-button" disabled={pending || draft.locales.length <= 1}
                      onClick={() => removeLanguage(row.locale)}>{t("Remove language")}</button>
                  </div>
                </div>;
              })}
            </div>}
          </FormTableRow>
          <FormTableRow label={t("Add language")} error={tagProblem ? <span role="alert">{tagProblem}</span> : undefined}>
            {control => <div className="ps-reading-add">
              <input {...control} className="form-control" value={tag} disabled={pending || draft.locales.length >= localeLimit}
                maxLength={35} placeholder="uk, de, ja…"
                onChange={event => { setTag(event.target.value); setTagProblem(""); }}
                onKeyDown={event => { if (event.key === "Enter") { event.preventDefault(); addLanguage(); } }}/>
              <button type="button" className="rc-button" disabled={pending || !tag.trim() || draft.locales.length >= localeLimit}
                onClick={addLanguage}>{t("Add language")}</button>
            </div>}
          </FormTableRow>
        </FormTable>
      </PostBox>

      {showFallbacks && opsSaved && <PostBox title={t("Language fallbacks")}>
        <FormTable>
          <FormTableRow label={to("Content fallback language")} description={to("Offer this published language edition when a requested article translation does not exist.")}>
            {control => <select {...control} className="form-select" style={{maxWidth: "16rem"}} value={contentFallback} disabled={pending}
              onChange={event => setContentFallback(event.target.value)}>
              <option value="">{to("None")}</option>
              {configuredLocales.map(lang => <option key={lang} value={lang}>{languageName(lang)} ({lang})</option>)}
              {contentFallback && !configuredLocales.includes(contentFallback) && <option value={contentFallback}>{contentFallback}</option>}
            </select>}
          </FormTableRow>
          <FormTableRow label={to("Search fallback language")} description={to("Offer a link to search this language when a reader's search returns no matches in another language.")}>
            {control => <select {...control} className="form-select" style={{maxWidth: "16rem"}} value={searchFallback} disabled={pending}
              onChange={event => setSearchFallback(event.target.value)}>
              <option value="">{to("None")}</option>
              {configuredLocales.map(lang => <option key={lang} value={lang}>{languageName(lang)} ({lang})</option>)}
              {searchFallback && !configuredLocales.includes(searchFallback) && <option value={searchFallback}>{searchFallback}</option>}
            </select>}
          </FormTableRow>
        </FormTable>
      </PostBox>}

      <FormActions>
        <button type="submit" className="ps-primary btn btn-primary" disabled={pending || !dirty || !valid || conflict}>{t("Save changes")}</button>
      </FormActions>
    </form>}
  </main>;
}
