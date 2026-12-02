import {useState} from "react";
import type {ArticleSummary} from "./api";
import {ReferencePicker} from "./reference-picker";
import {useMessages} from "./desk-language";
import {defineMessages} from "./desk-language-packs";

const messages = defineMessages("content-promotion-translation#screen", [
  "Link to an existing language edition",
  "Existing language edition",
  "Shared fields follow the selected edition; write the text independently.",
  "Source revision {revision}",
  "Choose a different language of the destination type.",
  "This package contains fields managed by the language group. Include only translated fields; shared and copy-once fields come from the selected edition.",
]);

export interface TranslationSource {content_id: string; revision: number; version: number;}

export function ContentPromotionTranslation({typeID, typeKey, locale, value, disabled, excludedIDs, onChange}: {
  typeID: string; typeKey: string; locale: string; value?: TranslationSource; disabled: boolean;
  excludedIDs: ReadonlySet<string>; onChange: (source?: TranslationSource) => void;
}) {
  const t = useMessages(messages);
  const [enabled, setEnabled] = useState(!!value);
  const [selected, setSelected] = useState<ArticleSummary>();
  const [invalid, setInvalid] = useState(false);
  const choose = (_id?: string, article?: ArticleSummary) => {
    if (!article || article.type_id !== typeID || article.locale === locale || excludedIDs.has(article.content_id) ||
      !Number.isSafeInteger(article.draft_revision) || article.draft_revision < 1 ||
      !Number.isSafeInteger(article.version) || article.version < 1) {
      setInvalid(true); setSelected(undefined); onChange();
      return;
    }
    setInvalid(false); setSelected(article);
    onChange({content_id: article.content_id, revision: article.draft_revision, version: article.version});
  };
  return <div className="ps-package-translation">
    <label><input type="checkbox" checked={enabled} disabled={disabled || !typeID} onChange={event => {
      setEnabled(event.target.checked); setInvalid(false); setSelected(undefined); onChange();
    }}/>{t("Link to an existing language edition")}</label>
    {enabled && <>
      <p className="ps-muted">{t("Shared fields follow the selected edition; write the text independently.")}</p>
      <ReferencePicker kind="article" label={t("Existing language edition")} value={value?.content_id ?? ""}
        summary={selected && selected.content_id === value?.content_id ? {id: selected.content_id, label: `${selected.title} (${selected.locale})`} : undefined}
        disabled={disabled} required autoOpen={false} loading={false} loadFailed={false}
        articleFilter={{typeKey}} selectedIDs={excludedIDs} onChange={choose}/>
      {invalid && <p role="alert">{t("Choose a different language of the destination type.")}</p>}
      {value && <p>{t("Source revision {revision}", {revision: String(value.revision)})}</p>}
    </>}
  </div>;
}

export function ContentPromotionConflict({code}: {code: string;}) {
  const t = useMessages(messages);
  return <p role="alert">{code === "translation_values_must_be_translated"
    ? t("This package contains fields managed by the language group. Include only translated fields; shared and copy-once fields come from the selected edition.") : code}</p>;
}
