import {useEffect, useId, useMemo, useState} from "react";
import {api, errorText} from "./api";
import type {ArticleSummary, ContentType, Session} from "./api";
import {defaultFilters} from "./editorial-calendar";
import {useDeskLanguage, useMessages} from "./desk-language";
import {DeskIcon} from "./desk-icons";
import type {DeskIconName} from "./desk-icons";
import {overviewMessages} from "./overview-messages";

export type OverviewDestination = "articles" | "reviews" | "calendar" | "mail";
type Message = keyof typeof overviewMessages;

interface Upcoming {
  schedule_id: string; content_id: string; title: string; locale: string; due_at: string;
  action: "publish" | "replace" | "withdraw";
}
type Section<T> = {state: "loading"} | {state: "ready"; items: T[]; more: boolean} | {state: "failed"; detail: string};

const actionLabels: Record<Upcoming["action"], Message> = {publish: "Publication", replace: "Replacement", withdraw: "Withdrawal"};
const recentLimit = 8;
const upcomingLimit = 5;

// Each section reads the first page of an existing endpoint. A failed or
// forbidden section stays local so the rest of the overview remains usable.
function useFirstPage<T>(path: string | null, attempt: number): Section<T> {
  const [section, setSection] = useState<Section<T>>({state: "loading"});
  useEffect(() => {
    if (!path) return;
    const request = new AbortController();
    setSection({state: "loading"});
    api<{items?: T[]; next?: string}>(path, "GET", undefined, undefined, request.signal).then(page => {
      if (!request.signal.aborted) setSection({state: "ready", items: page.items ?? [], more: !!page.next});
    }, error => {
      if (!request.signal.aborted) setSection({state: "failed", detail: errorText(error)});
    });
    return () => request.abort();
  }, [path, attempt]);
  return section;
}

function count(section: Section<unknown>) {
  if (section.state === "loading") return "…";
  if (section.state === "failed") return "—";
  return `${section.items.length}${section.more ? "+" : ""}`;
}

export function Overview({session, types, canCreate, onOpenArticle, onNewArticle, onNavigate}: {
  session: Session; types: ContentType[]; canCreate: boolean;
  onOpenArticle: (id: string) => void; onNewArticle: () => void; onNavigate: (destination: OverviewDestination) => void;
}) {
  const t = useMessages(overviewMessages);
  const {locale} = useDeskLanguage();
  const id = useId();
  const [attempt, setAttempt] = useState(0);
  const week = useMemo(() => {
    const {from, through, timezone} = defaultFilters();
    return {timezone, path: "/editorial-calendar?" + new URLSearchParams({from, through, timezone, state: "pending"})};
  }, []);
  const reviews = useFirstPage<{id: string}>("/reviews?pending=true", attempt);
  const upcoming = useFirstPage<Upcoming>(week.path, attempt);
  const mail = useFirstPage<{mail_id: string}>(session.can_operate ? "/mail?state=unknown&limit=50" : null, attempt);
  const recent = useFirstPage<ArticleSummary>("/content", attempt);
  const formats = useMemo(() => ({
    today: new Intl.DateTimeFormat(locale, {weekday: "long", day: "numeric", month: "long"}),
    weekday: new Intl.DateTimeFormat(locale, {timeZone: week.timezone, weekday: "short"}),
    day: new Intl.DateTimeFormat(locale, {timeZone: week.timezone, day: "numeric"}),
    due: new Intl.DateTimeFormat(locale, {timeZone: week.timezone, weekday: "short", day: "numeric", month: "short", hour: "numeric", minute: "2-digit"}),
  }), [locale, week.timezone]);
  const typeLabel = (typeID: string) => types.find(type => type.type_id === typeID)?.label ?? "";
  const publicSite = /^https?:\/\//i.test(session.public_origin) ? session.public_origin : "";

  const problem = (section: Section<unknown>) => section.state === "failed" && <div className="ps-notice">
    <p role="alert">{t("Could not load this section.")} <span lang="en">{section.detail}</span></p>
    <button type="button" onClick={() => setAttempt(value => value + 1)}>{t("Retry")}</button>
  </div>;
  const card = (section: Section<unknown>, icon: DeskIconName, label: Message, link: Message, destination: OverviewDestination) =>
    <button type="button" className="ps-overview-card" onClick={() => onNavigate(destination)}>
      <span className="ps-overview-card-label"><DeskIcon name={icon}/>{t(label)}</span>
      <strong>{count(section)}</strong>
      <span className="ps-overview-card-link">{t(link)}</span>
    </button>;

  return <main className="ps-main ps-overview" id="main">
    <div className="ps-page-heading">
      <div>
        <h1>{t("Overview")}</h1>
        <p className="ps-muted">{formats.today.format(new Date())} · {t("Times in {zone}", {zone: week.timezone})}</p>
      </div>
    </div>

    <section className="ps-overview-cards" aria-label={t("Needs attention")}>
      {card(reviews, "reviews", "Waiting for review", "Open reviews", "reviews")}
      {card(upcoming, "calendar", "Scheduled in the next 7 days", "Open calendar", "calendar")}
      {session.can_operate && card(mail, "mail", "Mail with unknown outcome", "Check mail", "mail")}
    </section>

    <div className="ps-overview-columns">
      <section className="ps-panel ps-overview-section" aria-labelledby={id + "-recent"}>
        <div className="ps-section-heading">
          <h2 id={id + "-recent"}>{t("Recent articles")}</h2>
          <button className="ps-quiet" type="button" onClick={() => onNavigate("articles")}>{t("All articles")}</button>
        </div>
        {recent.state === "loading" ? <p role="status" className="ps-muted">{t("Loading…")}</p> : problem(recent) ||
          (recent.state === "ready" && (recent.items.length === 0 ? <p className="ps-muted">{t("No articles yet.")}</p> :
            <ul className="ps-overview-list">{recent.items.slice(0, recentLimit).map(item => {
              const live = item.visibility === "public";
              const ahead = live && Number(item.draft_revision) > Number(item.published_revision ?? 0);
              return <li key={item.content_id}>
                <button type="button" className="ps-overview-row" onClick={() => onOpenArticle(item.content_id)}>
                  <span className="ps-overview-row-title">
                    <strong lang={item.title ? item.locale : undefined}>{item.title || t("Untitled article")}</strong>
                    <span className="ps-muted">{[typeLabel(item.type_id), item.locale].filter(Boolean).join(" · ")}</span>
                  </span>
                  <span className="ps-overview-row-state">
                    <span className="ps-state" data-live={live ? "true" : undefined}>
                      {t(live ? "Published" : item.visibility === "private" ? "Private" : "Draft")}
                    </span>
                    {ahead && <span className="ps-state" data-tone="draft">{t("Unpublished changes")}</span>}
                  </span>
                </button>
              </li>;
            })}</ul>))}
      </section>

      <div className="ps-overview-side">
        <section className="ps-panel ps-overview-section" aria-labelledby={id + "-upcoming"}>
          <h2 id={id + "-upcoming"}>{t("Coming up")}</h2>
          {upcoming.state === "loading" ? <p role="status" className="ps-muted">{t("Loading…")}</p> : problem(upcoming) ||
            (upcoming.state === "ready" && (upcoming.items.length === 0 ?
              <p className="ps-muted">{t("Nothing is scheduled for the next 7 days.")}</p> :
              <ol className="ps-overview-upcoming">{upcoming.items.slice(0, upcomingLimit).map(item => {
                const due = new Date(item.due_at);
                return <li key={item.schedule_id}>
                  <span className="ps-overview-date" aria-hidden="true">
                    <span>{formats.weekday.format(due)}</span><strong>{formats.day.format(due)}</strong>
                  </span>
                  <button type="button" className="ps-overview-row" onClick={() => onOpenArticle(item.content_id)}>
                    <strong lang={item.title ? item.locale : undefined}>{item.title || t("Untitled article")}</strong>
                    <span className="ps-muted">
                      <time dateTime={item.due_at}>{formats.due.format(due)}</time> · {item.locale} · {t(actionLabels[item.action] ?? "Publication")}
                    </span>
                  </button>
                </li>;
              })}</ol>))}
        </section>

        <section className="ps-panel ps-overview-section" aria-labelledby={id + "-actions"}>
          <h2 id={id + "-actions"}>{t("Quick actions")}</h2>
          <div className="ps-overview-actions">
            {canCreate && <button className="ps-primary" type="button" onClick={onNewArticle}>{t("New article")}</button>}
            <button type="button" onClick={() => onNavigate("calendar")}>{t("Open calendar")}</button>
            {publicSite && <a className="ps-link-button" href={publicSite} target="_blank" rel="noopener noreferrer">
              {publicSite.replace(/^https?:\/\//i, "")}<DeskIcon name="external" size={15}/>
            </a>}
          </div>
        </section>
      </div>
    </div>
  </main>;
}
