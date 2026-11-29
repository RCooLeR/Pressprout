import {ContentQualityDesk} from "../../content-quality";
import {EditorialCalendar} from "../../editorial-calendar";
import {EditorialQueue} from "../../editorial-review";
import {EditorialTools} from "../../editorial-tools";
import {FormSubmissions} from "../../form-submissions";
import {SEODrafts} from "../../seo-drafts";
import {deskMessage, defineDeskFeature} from "../../desk/registry";
import {workspaceMessages} from "../../workspace-messages";

// Reviews, reader contributions, the calendar, quality findings, SEO drafts and writing guides.
export const editorialFeature = defineDeskFeature({
  key: "editorial",
  screens: [
    {id: "reviews", path: "reviews", title: deskMessage(workspaceMessages, "Reviews"), visible: () => true, untranslated: true,
      render: ({articles}) => <EditorialQueue open={id => articles.open(id)}/>},
    {id: "contributions", path: "contributions", title: deskMessage(workspaceMessages, "Contributions"),
      visible: session => Boolean(session.can_review_forms),
      render: ({session, articles}) => <FormSubmissions canCreate={Boolean(articles.create)} canSetLocale={!session.locale}
        onOpen={id => { articles.open(id); articles.changed(); }}/>},
    {id: "calendar", path: "calendar", title: deskMessage(workspaceMessages, "Calendar"), visible: () => true, untranslated: true,
      render: ({session, articles}) => <EditorialCalendar onOpen={id => articles.open(id)} canEdit={session.can_edit && !session.content_id}
        canPublish={session.can_publish} timeZone={session.site_dates?.time_zone}/>},
    {id: "quality", path: "quality", title: deskMessage(workspaceMessages, "Quality"), visible: () => true, untranslated: true,
      render: ({articles}) => <ContentQualityDesk open={id => articles.open(id)}/>},
    {id: "seo", path: "seo", title: deskMessage(workspaceMessages, "SEO drafts"), visible: session => session.can_edit, untranslated: true,
      render: ({session, types, articles, setDirty, setBusy}) => <SEODrafts types={types} session={session} onOpen={id => articles.open(id)}
        onDirty={setDirty} onBusy={setBusy}/>},
    {id: "writing-guides", path: "writing-guides", title: deskMessage(workspaceMessages, "Writing guides"),
      visible: session => Boolean(session.can_manage_writing_guides), untranslated: true,
      render: ({setDirty, setBusy}) => <EditorialTools>{({WritingGuides}) => <WritingGuides onDirty={setDirty} onBusy={setBusy}/>}</EditorialTools>},
  ],
  menu: [
    {section: "editorial", screen: "reviews", order: 10},
    {section: "editorial", screen: "contributions", order: 20},
    {section: "editorial", screen: "calendar", order: 30},
    {section: "editorial", screen: "quality", order: 40},
    {section: "editorial", screen: "seo", order: 50},
    {section: "editorial", screen: "writing-guides", order: 60},
  ],
});
