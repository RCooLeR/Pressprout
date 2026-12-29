import {can, readsDrafts} from "../../api";
import {ContentQualityDesk} from "../../content-quality";
import {EditorialCalendar} from "../../editorial-calendar";
import {EditorialQueue} from "../../editorial-review";
import {EditorialTools} from "../../editorial-tools";
import {FormSubmissions} from "../../form-submissions";
import {deskMessage, defineDeskFeature} from "../../desk/registry";
import {workspaceMessages} from "../../workspace-messages";

// Reviews, reader contributions, the calendar, quality findings and writing guides. SEO drafts
// moved to the SEO section (features/seo), which keeps the old /admin/seo address.
export const editorialFeature = defineDeskFeature({
  key: "editorial",
  screens: [
    {id: "reviews", path: "reviews", title: deskMessage(workspaceMessages, "Reviews"), visible: readsDrafts,
      render: ({articles}) => <EditorialQueue open={id => articles.open(id)}/>},
    {id: "contributions", module: "forms", path: "contributions", title: deskMessage(workspaceMessages, "Contributions"),
      visible: session => can(session, "forms"),
      render: ({session, articles}) => <FormSubmissions canCreate={Boolean(articles.create)} canSetLocale={!session.locale}
        onOpen={id => { articles.open(id); articles.changed(); }}/>},
    {id: "calendar", path: "calendar", title: deskMessage(workspaceMessages, "Calendar"), visible: readsDrafts,
      render: ({session, articles, location}) => <EditorialCalendar due={location.query.get("due")} campaign={location.query.get("campaign")} onOpen={id => articles.open(id)} canEdit={can(session, "content")}
        canPublish={can(session, "publish")} timeZone={session.site_dates?.time_zone}/>},
    {id: "quality", module: "quality", path: "quality", title: deskMessage(workspaceMessages, "Quality"), visible: readsDrafts,
      render: ({articles}) => <ContentQualityDesk open={id => articles.open(id)}/>},
    {id: "writing-guides", module: "ai-assistant", path: "writing-guides", title: deskMessage(workspaceMessages, "Writing guides"),
      visible: session => can(session, "settings"),
      render: ({setDirty, setBusy}) => <EditorialTools>{({WritingGuides}) => <WritingGuides onDirty={setDirty} onBusy={setBusy}/>}</EditorialTools>},
  ],
  menu: [
    {section: "editorial", screen: "reviews", order: 10},
    {section: "editorial", screen: "calendar", order: 20},
    {section: "editorial", screen: "quality", order: 30},
    {section: "forms", screen: "contributions", order: 10},
    {section: "ai", screen: "writing-guides", order: 40},
  ],
});
