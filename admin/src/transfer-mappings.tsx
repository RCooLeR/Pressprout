import {ReferencePicker, useReferenceSummaries} from "./reference-picker";
import {SectionControl} from "./sections";
import type {SectionPin} from "./sections";
import {TaxonomySelector} from "./taxonomy";
import {useMessages} from "./desk-language";
import {defineMessages} from "./desk-language-packs";

const screenMessages = defineMessages("transfer-mappings#screen", [
  "Map source references",
  "Source section",
  "Revision {revision}",
  "Clear section mapping",
  "Source article",
  "Source image",
  "Source file",
  "Source category",
  "Source tag",
  "Destination",
  "Clear category mapping",
  "Clear tag mapping",
  "Destination article for {id}",
  "Destination image for {id}",
  "Destination file for {id}",
  "Clear mappings",
]);

const sourceLabels = {article: "Source article", image: "Source image", file: "Source file", video: "Source file",
  category: "Source category", tag: "Source tag", section: "Source section"} as const;
const destinationLabels = {article: "Destination article for {id}", image: "Destination image for {id}",
  file: "Destination file for {id}", video: "Destination file for {id}"} as const;


export interface TransferDependency {kind: "article" | "image" | "file" | "video" | "category" | "tag" | "section"; source_id: string; source_revision?: number;}
export interface TransferMappings {
  articles?: Record<string, string>; media?: Record<string, string>; terms?: Record<string, string>; sections?: Record<string, SectionPin>;
}

export function TransferMappingFields({dependencies, mappings, scope, locale, disabled, onChange}: {
  dependencies?: TransferDependency[]; mappings?: TransferMappings; scope: string;
  locale: string; disabled: boolean; onChange: (mappings: TransferMappings) => void;
}) {
  const t = useMessages(screenMessages);
  const articles = useReferenceSummaries("article", scope, Object.values(mappings?.articles ?? {}));
  const media = useReferenceSummaries("media", scope, Object.values(mappings?.media ?? {}));
  const hasMappings = Object.values(mappings ?? {}).some(group => Object.keys(group).length > 0);
  if (!dependencies?.length && !hasMappings) return null;
  return <fieldset disabled={disabled}>
    <legend>{t("Map source references")}</legend>
    {dependencies?.map(dependency => {
      if (dependency.kind === "section") {
        const key = `${dependency.source_id}@${dependency.source_revision}`;
        const pin = mappings?.sections?.[key];
        const update = (next?: SectionPin) => {
          const sections = {...mappings?.sections};
          if (next) sections[key] = next;
          else delete sections[key];
          onChange({...mappings, sections});
        };
        return <div key={`section:${key}`}>
          <p>{t("Source section")} <code dir="ltr">{dependency.source_id}</code> · {t("Revision {revision}", {revision: String(dependency.source_revision)})}</p>
          <SectionControl locale={locale} disabled={disabled} pinned={pin} link={update}/>
          {pin && <button type="button" onClick={() => update()}>{t("Clear section mapping")}</button>}
        </div>;
      }
      if (dependency.kind === "category" || dependency.kind === "tag") {
        const value = mappings?.terms?.[dependency.source_id] ?? "";
        return <div key={`terms:${dependency.source_id}`}>
          <p>{t(sourceLabels[dependency.kind])} <code dir="ltr">{dependency.source_id}</code>{value && <> · {t("Destination")} <code dir="ltr">{value}</code></>}</p>
          <TaxonomySelector locale={locale} value={value} disabled={disabled} kind={dependency.kind} change={id => {
            const terms = {...mappings?.terms};
            if (id) terms[dependency.source_id] = id;
            else delete terms[dependency.source_id];
            onChange({...mappings, terms});
          }}/>
          {value && <button type="button" onClick={() => {
            const terms = {...mappings?.terms};
            delete terms[dependency.source_id];
            onChange({...mappings, terms});
          }}>{dependency.kind === "category" ? t("Clear category mapping") : t("Clear tag mapping")}</button>}
        </div>;
      }
      const group = dependency.kind === "article" ? "articles" : "media";
      const summaries = group === "articles" ? articles : media;
      const value = mappings?.[group]?.[dependency.source_id] ?? "";
      const summary = summaries.lookup(value);
      const label = t(destinationLabels[dependency.kind], {id:dependency.source_id});
      return <div key={`${group}:${dependency.source_id}`}>
        <p>{t(sourceLabels[dependency.kind])} <code dir="ltr">{dependency.source_id}</code></p>
        <ReferencePicker kind={dependency.kind} label={label} value={value}
          summary={typeof summary === "object" ? summary : undefined} disabled={disabled} autoOpen={false}
          loading={!!value && !summary} loadFailed={summary === "failed"} onChange={id => {
            const selections = {...mappings?.[group]};
            if (id) selections[dependency.source_id] = id;
            else delete selections[dependency.source_id];
            onChange({...mappings, [group]: selections});
          }}/>
      </div>;
    })}
    {hasMappings && <button type="button" onClick={() => onChange({})}>{t("Clear mappings")}</button>}
  </fieldset>;
}
