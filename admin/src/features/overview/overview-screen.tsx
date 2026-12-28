import {can, readsDrafts} from "../../api";
import {useMemo} from "react";
import {ScreenHeader, ScreenOptions, usePostBoxLayout} from "@rcooler/react-admin";
import type {ContentType, Session} from "../../api";
import {useDeskLanguage, useMessages} from "../../desk-language";
import {useAdminPatternLabels} from "../../desk/admin-pattern-labels";
import {deskHref} from "../../desk/router";
import {overviewPaths} from "./overview-api";
import {SummaryProvider, useSummaryStore} from "./overview-data";
import {overviewMessages} from "./overview-messages";
import {attentionStrip, columnBreak, overviewLayoutKey} from "./overview-widgets";
import type {OverviewWidget} from "./overview-widgets";
import {PostBoxColumns} from "./ui/postbox-columns";
import {Activity} from "./widgets/activity";
import {analyticsWidget} from "./widgets/analytics";
import {AtAGlance} from "./widgets/at-a-glance";
import {NeedsAttention} from "./widgets/attention";
import {QuickDraft, useQuickDraft} from "./widgets/quick-draft";
import {SiteHealthWidget} from "./widgets/site-health";

// The overview: a WordPress-style dashboard. Needs attention cards above two columns of widgets
// (postboxes) that the reader may hide in Screen options, move and collapse; this browser keeps
// the layout. Each widget reads its own data.
export function OverviewScreen({session, types, canCreate, onDirty, onBusy}: {
  session: Session; types: ContentType[]; canCreate: boolean; onDirty: (dirty: boolean) => void; onBusy: (busy: boolean) => void;
}) {
  const t = useMessages(overviewMessages);
  const {locale} = useDeskLanguage();
  const labels = useAdminPatternLabels();
  const store = useSummaryStore();
  const siteZone = session.site_dates?.time_zone;
  const paths = useMemo(() => overviewPaths(session.user_id), [session.user_id, siteZone]);
  const draft = useQuickDraft(session, types, onDirty);
  const layout = usePostBoxLayout({storageKey: overviewLayoutKey});
  const today = useMemo(() => new Intl.DateTimeFormat(locale, {weekday: "long", day: "numeric", month: "long", timeZone: paths.timezone}).format(new Date()), [locale, paths.timezone]);

  const drafts = readsDrafts(session);
  const attention = drafts || can(session, "settings");
  const widgets: OverviewWidget[] = [
    ...drafts || can(session, "media") || can(session, "users") ? [{id: "glance", title: t("At a glance"), column: 0,
      render: () => <AtAGlance session={session} types={types} paths={paths}/>} satisfies OverviewWidget] : [],
    ...drafts ? [{id: "activity", title: t("Activity"), column: 0, render: () => <Activity paths={paths}/>} satisfies OverviewWidget] : [],
    ...canCreate && types.length ? [{id: "draft", title: t("Quick draft"), column: 1,
      render: () => <QuickDraft session={session} types={types} paths={paths} draft={draft} onBusy={onBusy}/>} satisfies OverviewWidget] : [],
    ...can(session, "settings") ? [{id: "health", title: t("Site health"), column: 1,
      render: () => <SiteHealthWidget session={session} paths={paths}/>} satisfies OverviewWidget] : [],
  ];
  const analytics = analyticsWidget(session, t("Analytics"));
  if (analytics) widgets.push(analytics);
  const choices = [...attention ? [{key: attentionStrip, label: t("Needs attention")}] : [], ...widgets.map(widget => ({key: widget.id, label: widget.title}))];

  return <SummaryProvider value={store}>
    <main className="ps-main ps-overview" id="main">
      <ScreenHeader title={t("Overview")} action={canCreate ? {label: t("New article"), href: deskHref("articles/new")} : undefined}
        meta={<ScreenOptions label={labels.screenOptions} applyLabel={labels.apply}
          boxes={{legend: labels.boxes, onToggle: (key, checked) => layout.setHidden(key, !checked),
            items: choices.map(choice => ({key: choice.key, label: choice.label, checked: !layout.isHidden(choice.key)}))}}/>}>
        <p className="ps-overview-today">{today} · {t("Times in {zone}", {zone: paths.timezone})}</p>
      </ScreenHeader>
      {attention && !layout.isHidden(attentionStrip) && <NeedsAttention session={session} paths={paths}/>}
      <PostBoxColumns className="ps-overview-columns" state={layout} breakId={columnBreak} labels={labels.postBox} idPrefix="ps-overview-box-"
        columns={[widgets.filter(widget => widget.column === 0), widgets.filter(widget => widget.column === 1)]}
        columnLabels={[t("First column"), t("Second column")]}/>
    </main>
  </SummaryProvider>;
}
