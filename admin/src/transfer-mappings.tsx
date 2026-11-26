import {ReferencePicker, useReferenceSummaries} from "./reference-picker";
import {SectionControl} from "./sections";
import type {SectionPin} from "./sections";
import {TaxonomySelector} from "./taxonomy";

export interface TransferDependency {kind: "article" | "image" | "file" | "category" | "tag" | "section"; source_id: string; source_revision?: number;}
export interface TransferMappings {
  articles?: Record<string, string>; media?: Record<string, string>; terms?: Record<string, string>; sections?: Record<string, SectionPin>;
}

export function TransferMappingFields({dependencies, mappings, scope, locale, disabled, onChange}: {
  dependencies?: TransferDependency[]; mappings?: TransferMappings; scope: string;
  locale: string; disabled: boolean; onChange: (mappings: TransferMappings) => void;
}) {
  const articles = useReferenceSummaries("article", scope, Object.values(mappings?.articles ?? {}));
  const media = useReferenceSummaries("media", scope, Object.values(mappings?.media ?? {}));
  const hasMappings = Object.values(mappings ?? {}).some(group => Object.keys(group).length > 0);
  if (!dependencies?.length && !hasMappings) return null;
  return <fieldset disabled={disabled}>
    <legend>Map source references</legend>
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
          <p>Source section <code>{dependency.source_id}</code> · Revision {String(dependency.source_revision)}</p>
          <SectionControl locale={locale} disabled={disabled} pinned={pin} link={update}/>
          {pin && <button type="button" onClick={() => update()}>Clear section mapping</button>}
        </div>;
      }
      if (dependency.kind === "category" || dependency.kind === "tag") {
        const value = mappings?.terms?.[dependency.source_id] ?? "";
        return <div key={`terms:${dependency.source_id}`}>
          <p>Source {dependency.kind} <code>{dependency.source_id}</code>{value && <> · Destination <code>{value}</code></>}</p>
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
          }}>Clear {dependency.kind} mapping</button>}
        </div>;
      }
      const group = dependency.kind === "article" ? "articles" : "media";
      const summaries = group === "articles" ? articles : media;
      const value = mappings?.[group]?.[dependency.source_id] ?? "";
      const summary = summaries.lookup(value);
      const label = `Destination ${dependency.kind} for ${dependency.source_id}`;
      return <div key={`${group}:${dependency.source_id}`}>
        <p>Source {dependency.kind} <code>{dependency.source_id}</code></p>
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
    {hasMappings && <button type="button" onClick={() => onChange({})}>Clear mappings</button>}
  </fieldset>;
}
