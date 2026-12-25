import {useEffect, useState} from "react";
import {Notice, ScreenHeader} from "@rcooler/react-admin";
import {useMessages} from "../../desk-language";
import {useAdminPatternLabels} from "../../desk/admin-pattern-labels";
import type {DeskScreenContext} from "../../desk/registry";
import {navigate} from "../../desk/router";
import {TermEditView} from "./term-edit-view";
import {TermListView} from "./term-list-view";
import {canonicalLocale, isTermID, taxonomyDescriptors, termListHref} from "./taxonomies";
import type {TaxonomyDescriptor} from "./taxonomies";
import {taxonomiesMessages, taxonomyTexts} from "./taxonomies-messages";
import type {ScreenNotice} from "./taxonomy-screen-parts";
import {useSiteLanguages, useTermLibrary} from "./use-term-library";

// One taxonomy's screen: /admin/taxonomies/<taxonomy> lists its terms in the language of
// ?locale= (the site's default language otherwise) and /admin/taxonomies/<taxonomy>/<term id>
// edits one. Terms of every site language load together, for the Languages column.
export function TaxonomyScreen({taxonomy, context}: {taxonomy: TaxonomyDescriptor; context: DeskScreenContext}) {
  const t = useMessages(taxonomiesMessages);
  const labels = useAdminPatternLabels();
  const texts = taxonomyTexts[taxonomy.key];
  const {session, location, rest, setDirty, setBusy, activeGarden, gardenKey} = context;
  const gardens = session.gardens ?? [];
  const targetGarden = activeGarden ?? gardens.find(g => g.main) ?? gardens[0];
  const activeGardenKey = targetGarden ? targetGarden.key : (gardenKey && gardenKey !== "all" ? gardenKey : "");
  const {languages, problem, retry} = useSiteLanguages(activeGardenKey);
  const siteLocales = languages?.locales ?? [];
  const locale = canonicalLocale(location.query.get("locale")) ?? languages?.defaultLocale ?? "";
  const loaded = locale && !siteLocales.includes(locale) ? [...siteLocales, locale] : siteLocales;
  const library = useTermLibrary(taxonomy.key, loaded, activeGardenKey);
  const [notices, setNotices] = useState<ScreenNotice[]>([]);

  if (!languages) {
    return <main className="ps-main ps-terms" id="main" aria-busy={!problem}>
      <ScreenHeader title={t(texts.plural)}>
        {problem ? <Notice tone="error">
          <p>{t("Could not load the site languages.")} <span lang="en">{problem}</span></p>
          <button type="button" className="rc-button" onClick={retry}>{t("Retry")}</button>
        </Notice> : <p role="status" className="ps-term-none">{labels.listTable.loading}</p>}
      </ScreenHeader>
    </main>;
  }
  const shared = {taxonomy, locale, siteLocales, library, location, notices, onNotices: setNotices, onDirty: setDirty, onBusy: setBusy,
    publicOrigin: session.public_origin, gardenID: targetGarden?.garden_id, gardenName: gardens.length > 1 ? targetGarden?.name : undefined};
  if (rest === "") return <TermListView {...shared}/>;
  if (isTermID(rest)) return <TermEditView {...shared} termID={rest.toLowerCase()}/>;
  return <UnknownTaxonomy/>;
}

/** /admin/taxonomies, the old Categories and tags address, opens Categories. */
export function TaxonomyIndex({rest}: {rest: string}) {
  useEffect(() => {
    if (rest === "") navigate(termListHref(taxonomyDescriptors[0]), {replace: true});
  }, [rest]);
  return rest === "" ? <main className="ps-main ps-terms" id="main" aria-busy="true"/> : <UnknownTaxonomy/>;
}

function UnknownTaxonomy() {
  const t = useMessages(taxonomiesMessages);
  return <main className="ps-main ps-terms" id="main">
    <ScreenHeader title={t("Unknown taxonomy")}>
      <Notice tone="error">
        <p>{t("This address names no taxonomy.")}</p>
        <p>{taxonomyDescriptors.map((taxonomy, index) => <span key={taxonomy.key}>{index > 0 && " · "}
          <a href={termListHref(taxonomy)}>{t(taxonomyTexts[taxonomy.key].plural)}</a></span>)}</p>
      </Notice>
    </ScreenHeader>
  </main>;
}
