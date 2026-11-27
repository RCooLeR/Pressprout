import {useLayoutEffect, useMemo, useRef, useState} from "react";
import {api, APIError, canonicalJSON, parseJSON, writeJSON} from "./api";
import type {Article} from "./api";
import {blockEditorProblem, BlocksEditor, savedOpaqueBlocks} from "./blocks";
import {classicReviewMessages, editableBlockCount} from "./classic-review-messages";
import {useDeskLanguage, useMessages} from "./desk-language";

const messages = {
  ...classicReviewMessages,
  "Convert WordPress ACF text": "Перетворити текст WordPress ACF",
  "Enter the WordPress meta key and ACF field key in the order they appear in the original theme. Select only text verified as public there.": "Введіть ключ метаданих WordPress і ключ поля ACF у порядку їх відображення в початковій темі. Вибирайте лише текст, який був там загальнодоступним.",
  "Field {number}": "Поле {number}",
  "WordPress meta key": "Ключ метаданих WordPress",
  "ACF field key": "Ключ поля ACF",
  "ACF Local JSON file (optional)": "Файл ACF Local JSON (необов’язково)",
  "Use an ACF Local JSON file when a retained field has no ACF key.": "Використовуйте файл ACF Local JSON, якщо збережене поле не має ключа ACF.",
  "Choose a valid ACF JSON file up to 2 MiB.": "Виберіть дійсний файл ACF JSON розміром до 2 МіБ.",
  "Remove ACF JSON file": "Вилучити файл ACF JSON",
  "Add field": "Додати поле",
  "Remove field {number}": "Вилучити поле {number}",
  "Use each WordPress meta key once.": "Використовуйте кожен ключ метаданих WordPress лише один раз.",
  "Enter a meta key starting with a letter and an ACF key starting with field_.": "Введіть ключ метаданих, що починається з літери, і ключ ACF, що починається з field_.",
  "Save or undo changes to the body before previewing ACF text.": "Збережіть або скасуйте зміни в тексті перед переглядом тексту ACF.",
  "Preview ACF text": "Переглянути текст ACF",
  "Preparing ACF text preview…": "Готуємо попередній перегляд тексту ACF…",
  "Could not preview ACF text.": "Не вдалося переглянути текст ACF.",
  "The saved draft changed. Review the latest draft before generating another preview.": "Збережена чернетка змінилася. Перевірте останню чернетку перед повторним переглядом.",
  "The selected fields require manual review.": "Вибрані поля потрібно перевірити вручну.",
  "Field {number} requires manual review.": "Поле {number} потрібно перевірити вручну.",
  "Field {number}: {reason}": "Поле {number}: {reason}",
  "The draft does not have one retained WordPress source.": "Чернетка не містить одного збереженого джерела WordPress.",
  "The source is missing this field or its ACF key.": "У джерелі немає цього поля або його ключа ACF.",
  "The source has more than one value or ACF key for this field.": "У джерелі для цього поля є кілька значень або ключів ACF.",
  "The ACF key does not match the retained field reference.": "Ключ ACF не відповідає збереженому посиланню на поле.",
  "This value cannot be converted to editable text.": "Це значення не можна перетворити на редагований текст.",
  "Fields containing media require manual review.": "Поля з медіафайлами потрібно перевірити вручну.",
  "Existing converted blocks differ from this selection. Review them before converting again.": "Наявні перетворені блоки відрізняються від вибраних полів. Перевірте їх перед повторним перетворенням.",
  "These fields already have native blocks.": "Ці поля вже мають нативні блоки.",
  "Proposed ACF blocks": "Запропоновані блоки ACF",
  "Whole-heading bold styling is converted to native headings. Other text emphasis is preserved.": "Заголовки, повністю виділені жирним, стають нативними заголовками. Інші виділення в тексті зберігаються.",
  "Add blocks to draft": "Додати блоки до чернетки",
  "Native blocks added to the working draft. Use Save draft to keep them.": "Нативні блоки додано до робочої чернетки. Натисніть «Зберегти чернетку», щоб зберегти зміни.",
  "Undo added blocks": "Скасувати додавання блоків",
} as const;

type Selection = {meta_key: string; field_key: string};
type Review = {body?: unknown; blocks?: number; plain_headings?: number; held?: string; selection?: number};
type NativeBlock = {id: string; type: string};
type BodyDocument = {format: "pressprout.blocks"; version: 1; blocks: NativeBlock[]; list_blocks?: string[]};
const emptySelection: Selection = {meta_key:"", field_key:""};
const maxSelections = 32;
const maxACFJSONBytes = 2 << 20;
const noOpaqueBlocks = new Set<string>();
const textBlockTypes = new Set(["core.paragraph", "core.heading", "core.rich-text", "core.list"]);
const metaKey = /^[A-Za-z][A-Za-z0-9_-]{0,127}$/;
const fieldKey = /^field_[A-Za-z0-9_]{1,122}$/;
const heldReasons: Record<string,keyof typeof messages> = {
  invalid_selection:"Enter a meta key starting with a letter and an ACF key starting with field_.",
  duplicate_selection:"Use each WordPress meta key once.",
  source_block_required:"The draft does not have one retained WordPress source.",
  missing_meta:"The source is missing this field or its ACF key.",
  ambiguous_meta:"The source has more than one value or ACF key for this field.",
  field_reference_mismatch:"The ACF key does not match the retained field reference.",
  unsupported_value:"This value cannot be converted to editable text.",
  media_not_supported:"Fields containing media require manual review.",
  conversion_conflict:"Existing converted blocks differ from this selection. Review them before converting again.",
  already_present:"These fields already have native blocks.",
  empty_source:"The retained source has no prose to convert.",
  shortcodes:"This source includes WordPress shortcodes.",
  block_editor_source:"This source uses WordPress block editor markup.",
  unsupported_inline_markup:"Some inline formatting or headings have no equivalent native block.",
  unsupported_structure:"The source has unbalanced tags or nested markup the editor cannot preserve.",
  unsupported_list:"A list uses a structure or formatting the native list editor cannot preserve.",
  unsupported_elements:"The source has elements outside the supported Classic text, list and image vocabulary.",
  unsupported_attributes:"The source uses formatting, link options or attributes the editor cannot preserve.",
  native_limits:"The conversion exceeds native document limits.",
};

function nativeDocument(value: unknown): BodyDocument | undefined {
  const doc = value as Partial<BodyDocument> | null;
  if (doc?.format === "pressprout.blocks" && doc.version === 1 && Array.isArray(doc.blocks) &&
    doc.blocks.every(block => typeof block?.id === "string" && typeof block.type === "string")) return doc as BodyDocument;
}

function reviewAdditions(before: BodyDocument, body: unknown) {
  const after = nativeDocument(body);
  if (!after || blockEditorProblem(body, savedOpaqueBlocks(before))) return;
  const {blocks: priorBlocks, list_blocks: priorRegistry, ...priorMetadata} = before;
  const {blocks: nextBlocks, list_blocks: nextRegistry, ...nextMetadata} = after;
  const priorLists = priorRegistry ?? [];
  const nextLists = nextRegistry ?? [];
  if (!Array.isArray(priorLists) || !Array.isArray(nextLists) ||
    canonicalJSON(priorMetadata) !== canonicalJSON(nextMetadata) ||
    canonicalJSON(priorLists) !== canonicalJSON(nextLists.slice(0,priorLists.length))) return;
  const prior = new Set(priorBlocks.map(block => block.id));
  const retained = nextBlocks.filter(block => prior.has(block.id));
  const additions = nextBlocks.filter(block => !prior.has(block.id));
  if (canonicalJSON(retained) !== canonicalJSON(priorBlocks) ||
    additions.some(block => !textBlockTypes.has(block.type))) return;
  const ids = new Set(additions.map(block => block.id));
  if (ids.size !== additions.length) return;
  return {body:writeJSON(body,true), blocks:additions.length, visible:writeJSON({
    format:after.format,version:after.version,blocks:additions,
    list_blocks:nextLists.filter(id => ids.has(id)),
  },true)};
}

export function ACFBodyReviewPanel({article, body, disabled, apply, onStale}: {
  article: Article; body: string; disabled: boolean; apply: (next: string) => void; onStale: () => Promise<void>;
}) {
  const t = useMessages(messages);
  const {locale} = useDeskLanguage();
  const original = useMemo(() => nativeDocument(article.body), [article.body]);
  const savedBody = useMemo(() => writeJSON(article.body,true), [article.body]);
  const [fields, setFields] = useState([emptySelection]);
  const [acf, setACF] = useState<{value?: unknown; loading?: boolean; invalid?: boolean}>({});
  const [review, setReview] = useState<Review>();
  const [problem, setProblem] = useState<"Could not preview ACF text." | "The saved draft changed. Review the latest draft before generating another preview.">();
  const [busy, setBusy] = useState(false);
  const [applied, setApplied] = useState("");
  const active = useRef<AbortController | undefined>(undefined);
  const fileInput = useRef<HTMLInputElement>(null);
  const fileAttempt = useRef(0);
  const current = body === savedBody;
  const selection = fields.map(({meta_key,field_key}) => ({meta_key:meta_key.trim(),field_key:field_key.trim()}));
  const metaKeys = selection.map(field => field.meta_key).filter(Boolean);
  const duplicates = new Set(metaKeys).size !== metaKeys.length;
  const invalidKey = selection.some(field => (field.meta_key && !metaKey.test(field.meta_key)) || (field.field_key && !fieldKey.test(field.field_key)));
  const valid = !acf.invalid && !acf.loading && !duplicates && !invalidKey && selection.every(field => field.meta_key && field.field_key);
  const proposal = useMemo(() => original && review && !review.held && review.body ? reviewAdditions(original,review.body) : undefined, [original,review]);

  useLayoutEffect(() => {
    if (!current || disabled) {
      setBusy(false);
      setReview(undefined);
    }
    return () => active.current?.abort();
  }, [current, disabled]);

  if (!original?.blocks.some(block => block.type === "wordpress.source")) return null;

  function change(next: Selection[]) {
    active.current?.abort();
    setBusy(false);
    setFields(next);
    setReview(undefined);
    setProblem(undefined);
  }

  async function readACF(file?: File) {
    const attempt = ++fileAttempt.current;
    change(fields);
    if (!file) {
      setACF({});
      return;
    }
    if (file.size > maxACFJSONBytes) {
      setACF({invalid:true});
      return;
    }
    setACF({loading:true});
    try {
      const value = parseJSON(await file.text());
      if (attempt === fileAttempt.current) setACF(value && typeof value === "object" ? {value} : {invalid:true});
    } catch {
      if (attempt === fileAttempt.current) setACF({invalid:true});
    }
  }

  async function preview() {
    if (!current || !valid || busy || disabled) return;
    const request = new AbortController();
    active.current?.abort();
    active.current = request;
    setBusy(true);
    setReview(undefined);
    setProblem(undefined);
    try {
      const result = await api<Review>(`/content/${article.content_id}/acf-body-review`, "POST",
        {fields:selection,acf:acf.value}, article.version, request.signal);
      if (!request.signal.aborted) setReview(result);
    } catch (error) {
      if (request.signal.aborted) return;
      if (error instanceof APIError && error.status === 412) {
        setProblem("The saved draft changed. Review the latest draft before generating another preview.");
        await onStale().catch(() => {});
      } else setProblem("Could not preview ACF text.");
    } finally {
      if (!request.signal.aborted) setBusy(false);
    }
  }

  const appliedToBody = applied !== "" && body === applied;
  const held = review?.held;
  const reason = held && Object.hasOwn(heldReasons,held) ? t(heldReasons[held]) : "";
  return <details lang={locale}>
    <summary>{t("Convert WordPress ACF text")}</summary>
    <p>{t("Enter the WordPress meta key and ACF field key in the order they appear in the original theme. Select only text verified as public there.")}</p>
    {!current && !appliedToBody && <p>{t("Save or undo changes to the body before previewing ACF text.")}</p>}
    {appliedToBody && <>
      <p role="status">{t("Native blocks added to the working draft. Use Save draft to keep them.")}</p>
      <button type="button" disabled={disabled} onClick={() => {apply(savedBody);setApplied("");}}>{t("Undo added blocks")}</button>
    </>}
    {fields.map((field,index) => <fieldset key={index}>
      <legend>{t("Field {number}",{number:index+1})}</legend>
      {(["meta_key","field_key"] as const).map(key => <label key={key}>{t(key === "meta_key" ? "WordPress meta key" : "ACF field key")}
        <input value={field[key]} maxLength={128} disabled={disabled} onChange={event => change(fields.map((row,at) =>
          at === index ? {...row,[key]:event.target.value} : row))}/>
      </label>)}
      {fields.length > 1 && <button type="button" disabled={disabled} onClick={() => change(fields.filter((_,at) => at !== index))}>
        {t("Remove field {number}",{number:index+1})}
      </button>}
    </fieldset>)}
    <label>{t("ACF Local JSON file (optional)")}
      <input ref={fileInput} type="file" accept=".json,application/json" disabled={disabled}
        onChange={event => void readACF(event.target.files?.[0])}/>
    </label>
    <p className="ps-muted">{t("Use an ACF Local JSON file when a retained field has no ACF key.")}</p>
    {(acf.value !== undefined || acf.invalid || acf.loading) && <button type="button" disabled={disabled} onClick={() => {
      if (fileInput.current) fileInput.current.value = "";
      void readACF();
    }}>{t("Remove ACF JSON file")}</button>}
    {acf.invalid && <p role="alert">{t("Choose a valid ACF JSON file up to 2 MiB.")}</p>}
    {duplicates && <p role="status">{t("Use each WordPress meta key once.")}</p>}
    {invalidKey && <p role="status">{t("Enter a meta key starting with a letter and an ACF key starting with field_.")}</p>}
    <div className="ps-actions">
      <button type="button" disabled={disabled || fields.length >= maxSelections} onClick={() => change([...fields,emptySelection])}>{t("Add field")}</button>
      <button type="button" disabled={disabled || !current || !valid || busy} onClick={() => void preview()}>{t("Preview ACF text")}</button>
    </div>
    {busy && <p role="status">{t("Preparing ACF text preview…")}</p>}
    {current && problem && <p role="alert">{t(problem)}</p>}
    {current && held && <p role="status">{typeof review.selection === "number" && Number.isSafeInteger(review.selection) &&
      review.selection >= 1 && review.selection <= fields.length ? (reason ? t("Field {number}: {reason}",{number:review.selection,reason}) :
        t("Field {number} requires manual review.",{number:review.selection})) : reason || t("The selected fields require manual review.")}</p>}
    {current && review && !review.held && (proposal?.blocks === 0 || (review.blocks === 0 && !review.body)) &&
      <p role="status">{t("These fields already have native blocks.")}</p>}
    {current && review && !review.held && !proposal && review.blocks !== 0 && <p role="alert">{t("Could not preview ACF text.")}</p>}
    {current && proposal && proposal.blocks > 0 && <section aria-label={t("Proposed ACF blocks")}>
      <p>{editableBlockCount(locale,proposal.blocks)}</p>
      {!!review?.plain_headings && <p className="ps-muted">{t("Whole-heading bold styling is converted to native headings. Other text emphasis is preserved.")}</p>}
      <BlocksEditor preferStructured value={proposal.visible} change={() => {}} disabled referenceScope={article.content_id}
        locale={article.locale} savedOpaque={noOpaqueBlocks}/>
      <button type="button" disabled={disabled || busy} onClick={() => {
        apply(proposal.body);
        setApplied(proposal.body);
        setReview(undefined);
      }}>{t("Add blocks to draft")}</button>
    </section>}
  </details>;
}
