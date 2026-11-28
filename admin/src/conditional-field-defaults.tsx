import {useMemo, useState} from "react";
import type {ConditionalFieldDefault, Field, FieldConditions, FieldPredicate} from "./api";
import {writeJSON} from "./api";
import {move} from "./blocks";
import {translateMessage, useMessages} from "./desk-language";
import type {DeskLocale} from "./desk-language";
import {editorDefaultProblem, FieldDefaultEditor, initialEditorDefault} from "./field-default";
import {fieldRoot} from "./field-permissions";

const messages = {
  "Conditional editor defaults": "Умовні значення за замовчуванням",
  "The first matching rule fills a new value. If no rule matches, Desk uses the editor default or leaves the usual starting value. Saved values stay as entered.":
    "Перше відповідне правило заповнює нове значення. Якщо жодне правило не підходить, редакція використовує значення за замовчуванням або звичайне початкове значення. Збережені значення залишаються такими, як їх введено.",
  "Add a text, checkbox, or choice-list field in this row or an enclosing row to use as a condition.":
    "Щоб задати умову, додайте текстове поле, прапорець або список варіантів у цей чи батьківський рядок.",
  "Add conditional rule":"Додати умовне правило",
  "Rule {number}":"Правило {number}",
  "Move rule {number} up":"Перемістити правило {number} вище",
  "Move rule {number} down":"Перемістити правило {number} нижче",
  "Remove rule {number}":"Вилучити правило {number}",
  "Any group may match. Every condition within a group must match.":"Може відповідати будь-яка група. У межах групи мають виконуватися всі умови.",
  "Group {number}":"Група {number}",
  "Add alternative group":"Додати альтернативну групу",
  "Remove group {number}":"Вилучити групу {number}",
  "Condition field":"Поле умови",
  "Choose a field in this scope":"Виберіть поле в цій області",
  "Comparison":"Порівняння",
  "Equals":"Дорівнює",
  "Does not equal":"Не дорівнює",
  "Is empty":"Порожнє",
  "Is not empty":"Не порожнє",
  "Is unchecked or unset":"Не позначено або не задано",
  "Comparison value":"Значення для порівняння",
  "Checked":"Позначено",
  "Unchecked":"Не позначено",
  "Add condition":"Додати умову",
  "Remove condition {number}":"Вилучити умову {number}",
  "Use no more than eight conditional rules.":"Використайте не більше восьми умовних правил.",
  "Each rule needs a nonempty condition group.":"Для кожного правила потрібна непорожня група умов.",
  "Choose an available condition field and comparison.":"Виберіть доступне поле умови та порівняння.",
  "Use up to 512 UTF-8 bytes in each comparison value.":"Використайте до 512 байтів UTF-8 для кожного значення порівняння.",
  "Conditional rules for one field must fit in 64 KiB of JSON.":"Умовні правила одного поля мають уміщатися в 64 КіБ JSON.",
  "Use a default value that matches the field kind.":"Виберіть значення за замовчуванням, яке відповідає типу поля.",
} as const;

const maxRules = 8;
const maxGroupSize = 16;
const encoder = new TextEncoder();
const operatorLabels = {
  "==":"Equals",
  "!=":"Does not equal",
  "==empty":"Is empty",
  "!=empty":"Is not empty",
  unchecked:"Is unchecked or unset",
} as const;
type Operator = FieldPredicate["operator"];
const takesValue = (op:Operator) => op === "==" || op === "!=";

export function scopeControllers(field:Field, definitions:ReadonlyMap<string,Field>) {
  const ancestors = new Set<string>();
  let parent = field.parent_id ?? fieldRoot;
  while (!ancestors.has(parent)) {
    ancestors.add(parent);
    if (parent === fieldRoot) break;
    parent = definitions.get(parent)?.parent_id ?? fieldRoot;
  }
  return [...definitions.values()].filter(controller=>controller.id !== field.id &&
    ancestors.has(controller.parent_id ?? fieldRoot) &&
    (controller.kind === "text" || controller.kind === "boolean" || controller.choice_list));
}

function operators(controller?:Field):Operator[] {
  const common:Operator[] = ["==","!=","!=empty"];
  if (controller?.kind === "text") common.push("==empty");
  if (controller?.kind === "boolean") common.push("unchecked");
  return common;
}

export function translateConditionalDefaultProblem(locale:DeskLocale, problem:string) {
  return Object.hasOwn(messages,problem) ? translateMessage(locale,messages,problem as keyof typeof messages) : undefined;
}

export function conditionalDefaultProblem(field:Field, definitions:ReadonlyMap<string,Field>) {
  const rules = field.conditional_defaults;
  if (!rules?.length) return "";
  if (rules.length > maxRules) return "Use no more than eight conditional rules.";
  const initial = initialEditorDefault(field);
  const controllers = new Map(scopeControllers(field,definitions).map(controller=>[controller.id,controller]));
  for (const {when,value} of rules) {
    if (initial === undefined || typeof initial !== typeof value || Array.isArray(initial) !== Array.isArray(value)) {
      return "Use a default value that matches the field kind.";
    }
    if (!when.length || when.length > maxGroupSize || when.some(group=>!group.length || group.length > maxGroupSize)) {
      return "Each rule needs a nonempty condition group.";
    }
    for (const group of when) {
      for (const predicate of group) {
        const controller = controllers.get(predicate.field_id);
        const argument = predicate.value ?? "";
        if (!controller || !operators(controller).includes(predicate.operator) ||
            (!takesValue(predicate.operator) && argument !== "") ||
            (takesValue(predicate.operator) && controller.kind === "boolean" && argument !== "0" && argument !== "1")) {
          return "Choose an available condition field and comparison.";
        }
        if (encoder.encode(argument).length > 512 || /[\0\p{Cs}]/u.test(argument)) {
          return "Use up to 512 UTF-8 bytes in each comparison value.";
        }
      }
    }
    const problem = editorDefaultProblem({...field,editor_default:value});
    if (problem) return problem;
  }
  // Match Go's encoding/json escaping in the stored document's size limit.
  const encoded = writeJSON(rules).replace(/[<>&\u2028\u2029]/gu,ch=>"\\u"+ch.charCodeAt(0).toString(16).padStart(4,"0"));
  if (encoder.encode(encoded).length > 64 * 1024) return "Conditional rules for one field must fit in 64 KiB of JSON.";
  return "";
}

export function defaultPredicate(controller?:Field): FieldPredicate {
  return {field_id:controller?.id ?? "",operator:"==",value:controller?.kind === "boolean" ? "1" : undefined};
}

export function ConditionGroupsEditor({groups, controllers, disabled, update}:{
  groups:FieldConditions; controllers:Field[]; disabled:boolean; update:(groups:FieldConditions)=>void;
}) {
  const t = useMessages(messages);
  const replaceGroup = (index:number, next:FieldPredicate[])=>update(groups.map((group,at)=>at===index ? next : group));
  return <>
    <p className="ps-muted">{t("Any group may match. Every condition within a group must match.")}</p>
    {groups.map((group,groupIndex)=><fieldset className="ps-field" key={groupIndex}>
      <legend>{t("Group {number}",{number:groupIndex+1})}</legend>
      {group.map((predicate,index)=>{
        const controller = controllers.find(field=>field.id === predicate.field_id);
        const allowed = operators(controller);
        const set = (rule:FieldPredicate)=>replaceGroup(groupIndex,group.map((current,at)=>at===index ? rule : current));
        return <div className="ps-form-row" key={index}>
          <label>{t("Condition field")}
            <select aria-label={t("Condition field")} value={controller?.id ?? ""} disabled={disabled} onChange={event=>
              set(defaultPredicate(controllers.find(field=>field.id === event.target.value)))}>
              <option value="" disabled>{t("Choose a field in this scope")}</option>
              {controllers.map(field=><option key={field.id} value={field.id}>{field.label || field.key || field.id}</option>)}
            </select>
          </label>
          <label>{t("Comparison")}
            <select aria-label={t("Comparison")} value={predicate.operator} disabled={disabled || !controller} onChange={event=>{
              const operator = event.target.value as Operator;
              const value = takesValue(operator) ? predicate.value ?? (controller?.kind === "boolean" ? "1" : undefined) : undefined;
              set({...predicate,operator,value});
            }}>
              {!allowed.includes(predicate.operator) && <option value={predicate.operator} disabled>{t(operatorLabels[predicate.operator])}</option>}
              {allowed.map(op=><option key={op} value={op}>{t(operatorLabels[op])}</option>)}
            </select>
          </label>
          {takesValue(predicate.operator) && <label>{t("Comparison value")}
            {controller?.kind === "boolean" ?
              <select aria-label={t("Comparison value")} value={predicate.value ?? "1"} disabled={disabled}
                onChange={event=>set({...predicate,value:event.target.value})}>
                <option value="1">{t("Checked")}</option><option value="0">{t("Unchecked")}</option>
              </select> :
              <input value={predicate.value ?? ""} disabled={disabled || !controller}
                onChange={event=>set({...predicate,value:event.target.value || undefined})}/>}
          </label>}
          <button type="button" disabled={disabled || group.length <= 1}
            onClick={()=>replaceGroup(groupIndex,group.filter((_,at)=>at!==index))}>{t("Remove condition {number}",{number:index+1})}</button>
        </div>;
      })}
      <button type="button" disabled={disabled || group.length >= maxGroupSize || !controllers.length}
        onClick={()=>replaceGroup(groupIndex,[...group,defaultPredicate(controllers[0])])}>{t("Add condition")}</button>
      <button type="button" disabled={disabled || groups.length <= 1}
        onClick={()=>update(groups.filter((_,index)=>index!==groupIndex))}>{t("Remove group {number}",{number:groupIndex+1})}</button>
    </fieldset>)}
    <button type="button" disabled={disabled || groups.length >= maxGroupSize || !controllers.length}
      onClick={()=>update([...groups,[defaultPredicate(controllers[0])]])}>{t("Add alternative group")}</button>
  </>;
}

export function ConditionalDefaultEditor({field, definitions, disabled, update}:{
  field:Field; definitions:ReadonlyMap<string,Field>; disabled:boolean;
  update:(rules:ConditionalFieldDefault[] | undefined)=>void;
}) {
  const t = useMessages(messages);
  const [open,setOpen] = useState(false);
  const initial = initialEditorDefault(field);
  const controllers = useMemo(()=>open ? scopeControllers(field,definitions) : [],[definitions,field,open]);
  const rules = field.conditional_defaults ?? [];
  if (initial === undefined) return null;
  const patch = (index:number, next:Partial<ConditionalFieldDefault>)=>
    update(rules.map((rule,at)=>at===index ? {...rule,...next} : rule));
  return <details onToggle={event=>setOpen(event.currentTarget.open)}>
    <summary>{t("Conditional editor defaults")}</summary>
    {open && <>
      <p>{t("The first matching rule fills a new value. If no rule matches, Desk uses the editor default or leaves the usual starting value. Saved values stay as entered.")}</p>
      {!controllers.length && <p>{t("Add a text, checkbox, or choice-list field in this row or an enclosing row to use as a condition.")}</p>}
      {!!rules.length && <ol>{rules.map((rule,index)=>{
        const position = {number:index+1};
        return <li key={index}>
          <fieldset className="ps-field">
            <legend>{t("Rule {number}",position)}</legend>
            <ConditionGroupsEditor groups={rule.when} controllers={controllers} disabled={disabled} update={when=>patch(index,{when})}/>
            <FieldDefaultEditor field={{...field,editor_default:rule.value}} explicit disabled={disabled}
              update={value=>{if (value !== undefined) patch(index,{value});}}/>
            <div className="ps-actions">
              <button type="button" disabled={disabled || index===0} onClick={()=>update(move(rules,index,index-1))}>{t("Move rule {number} up",position)}</button>
              <button type="button" disabled={disabled || index===rules.length-1} onClick={()=>update(move(rules,index,index+1))}>{t("Move rule {number} down",position)}</button>
              <button type="button" disabled={disabled} onClick={()=>update(rules.length===1 ? undefined : rules.filter((_,at)=>at!==index))}>
                {t("Remove rule {number}",position)}
              </button>
            </div>
          </fieldset>
        </li>;
      })}</ol>}
      <button type="button" disabled={disabled || rules.length >= maxRules || !controllers.length}
        onClick={()=>update([...rules,{when:[[defaultPredicate(controllers[0])]],value:initial}])}>{t("Add conditional rule")}</button>
    </>}
  </details>;
}
