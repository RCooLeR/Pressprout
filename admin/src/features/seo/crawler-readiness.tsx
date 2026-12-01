import {useEffect, useId, useState} from "react";
import {Notice, PostBox, ScreenHeader} from "@rcooler/react-admin";
import {errorText} from "../../api";
import {useDeskLanguage, useMessages} from "../../desk-language";
import {deskHref} from "../../desk/router";
import {loadCrawlerReadiness, siteSEORequest} from "./seo-api";
import type {CrawlerReadinessReport, SiteSEO} from "./seo-api";
import {crawlerReadinessMessages} from "./crawler-readiness-messages";

export function CrawlerReadiness() {
  const t = useMessages(crawlerReadinessMessages);
  const {locale} = useDeskLanguage();
  const id = useId();
  const [report, setReport] = useState<CrawlerReadinessReport>();
  const [runtimeProblem, setRuntimeProblem] = useState<unknown>();
  const [runtimeAttempt, setRuntimeAttempt] = useState(0);
  const [settings, setSettings] = useState<SiteSEO>();
  const [seoProblem, setSEOProblem] = useState<unknown>();
  const [seoAttempt, setSEOAttempt] = useState(0);

  useEffect(() => {
    const controller = new AbortController();
    setReport(undefined);
    setRuntimeProblem(undefined);
    loadCrawlerReadiness(controller.signal).then(value => {
      if (!controller.signal.aborted) setReport(value);
    }).catch(error => {
      if (!controller.signal.aborted) setRuntimeProblem(error);
    });
    return () => controller.abort();
  }, [runtimeAttempt]);

  useEffect(() => {
    const controller = new AbortController();
    setSettings(undefined);
    setSEOProblem(undefined);
    siteSEORequest("GET", undefined, undefined, controller.signal).then(value => {
      if (!controller.signal.aborted) setSettings(value.settings);
    }).catch(error => {
      if (!controller.signal.aborted) setSEOProblem(error);
    });
    return () => controller.abort();
  }, [seoAttempt]);

  const runtime = report?.runtime;
  const enabled = (value: boolean | undefined) => {
    if (value === undefined) return t("Not reported");
    return value ? t("Enabled") : t("Disabled");
  };
  const external = {target: "_blank", rel: "noopener noreferrer"} as const;
  return <main id="main" className="ps-main ps-seo-screen" lang={locale}>
    <ScreenHeader title={t("Crawler readiness")}/>
    <p className="ps-screen-lead">{t("Configuration on this server, not an external audit.")}</p>
    <div className="ps-seo-boxes">
      <PostBox title={t("Search indexing")}>
        {seoProblem !== undefined ? <Notice tone="error">
          <p>{t("Could not load SEO settings.")} <span lang="en">{errorText(seoProblem)}</span></p>
          <button className="rc-button" type="button" onClick={() => setSEOAttempt(value => value + 1)}>{t("Retry")}</button>
        </Notice> : !settings ? <p role="status">{t("Loading SEO settings…")}</p> :
          <p>{settings.robots_txt?.trim() ? t("Custom robots rules") : t("Default robots rules")}</p>}
        <p>{t("Robots directives request crawler behavior; they do not restrict access or confirm search indexing.")}</p>
        <ul>
          {report && <>
            <li><a href={report.robots_url} {...external}><code>robots.txt</code></a></li>
            <li><a href={report.sitemap_url} {...external}><code>sitemap.xml</code></a></li>
          </>}
          <li><a href={deskHref("seo/settings", {tab: "robots"})}>{t("SEO settings")} · robots.txt</a></li>
          <li><a href={deskHref("seo/settings", {tab: "titles"})}>{t("Titles & Meta")}</a></li>
        </ul>
      </PostBox>
      <PostBox title={t("AI reading")}>
        {runtimeProblem !== undefined ? <Notice tone="error">
          <p>{t("Could not load server configuration.")} <span lang="en">{errorText(runtimeProblem)}</span></p>
          <button className="rc-button" type="button" onClick={() => setRuntimeAttempt(value => value + 1)}>{t("Retry")}</button>
        </Notice> : !report ? <p role="status">{t("Loading server configuration…")}</p> : <>
          <dl>
            <dt>{t("Public content API")}</dt><dd>{enabled(runtime?.public_content_api)}</dd>
            <dt>{t("Agent reading index")}</dt><dd>{enabled(runtime?.llms_txt)}</dd>
          </dl>
          {(runtime?.public_content_api || runtime?.llms_txt) && <ul>
            {runtime?.public_content_api && runtime.schema_url && <li><a href={runtime.schema_url} {...external}>OpenAPI</a></li>}
            {runtime?.llms_txt && runtime.llms_txt_url && <li><a href={runtime.llms_txt_url} {...external}><code>llms.txt</code></a></li>}
          </ul>}
          {runtime && <section aria-labelledby={`${id}-routes`}>
            <h3 id={`${id}-routes`}>{t("Configured routes")} <span>({new Intl.NumberFormat(locale).format(runtime.configured_routes.length)})</span></h3>
            <p>{t("Configured routes may be omitted from the public index when they are unavailable or ineligible.")}</p>
            {!runtime.configured_routes.length ? <p>{t("No routes are selected.")}</p> : <ul>
              {runtime.configured_routes.map(route => <li key={route.path}>
                <code dir="ltr">{route.path}</code>{" · "}<a href={route.html_url} {...external}>HTML</a>
                {runtime.public_content_api && route.markdown_url && <> · <a href={route.markdown_url} {...external}>Markdown</a></>}
              </li>)}
            </ul>}
          </section>}
        </>}
        <p>{t("Runtime options are managed by the server operator.")}</p>
        <p>{t("Markdown may omit presentation content. Canonical HTML remains the complete public view.")}</p>
      </PostBox>
      <PostBox title={t("Model training")}>
        <p>{t("Public reading access and llms.txt do not grant training permission. This CMS records no separate training-permission setting.")}</p>
        <p>{t("Review crawler-specific robots rules for your policy. Crawler compliance has not been checked.")}</p>
        <a href={deskHref("seo/settings", {tab: "robots"})}>{t("SEO settings")} · robots.txt</a>
      </PostBox>
    </div>
  </main>;
}
