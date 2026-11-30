import {useId, useState} from "react";
import {createPortal} from "react-dom";
import {errorText} from "../../../api";
import {useDeskLanguage, useMessages} from "../../../desk-language";
import {Modal} from "../../media/ui/modal";
import {BlockIcon} from "./block-icons";
import type {IconName} from "./block-icons";
import {blockEditorMessages} from "./block-editor-messages";
import type {ObjectValue} from "./block-model";
import {patternBlockLimit, patternDocument, patternTitleLimit, savedPatternsAPI} from "./saved-patterns";
import type {SavedPatternSummary} from "./saved-patterns";

// "Create pattern": a name and the blocks to save, in document order. The block the author
// started from is chosen; any other block that a pattern can hold can join it. Blocks a pattern
// cannot hold (flexible rows, WordPress source, extension blocks, images without a version) are
// left out of the list.

export interface PatternCandidate {
  id: string;
  number: number;
  icon: IconName;
  label: string;
  excerpt: string;
  block: ObjectValue;
}

export function CreatePatternDialog({candidates, lists, initial, onCreated, onClose}: {
  candidates: readonly PatternCandidate[];
  /** The article's registered lists (list_blocks). */
  lists: readonly string[];
  /** The block the author started from. */
  initial: string;
  onCreated: (pattern: SavedPatternSummary) => void;
  onClose: () => void;
}) {
  const t = useMessages(blockEditorMessages);
  const {locale: deskLocale} = useDeskLanguage();
  const id = useId();
  const [title, setTitle] = useState("");
  const [chosen, setChosen] = useState<ReadonlySet<string>>(() => new Set(candidates.some(candidate => candidate.id === initial) ? [initial] : []));
  const [problem, setProblem] = useState("");
  const [busy, setBusy] = useState(false);
  const picked = candidates.filter(candidate => chosen.has(candidate.id));
  const tooMany = picked.length > patternBlockLimit;
  const ready = !!title.trim() && picked.length > 0 && !tooMany && !busy;
  const create = async () => {
    if (!ready) return;
    setBusy(true);
    setProblem("");
    try {
      const pattern = await savedPatternsAPI.create(title.trim(), patternDocument(picked.map(candidate => candidate.block), lists));
      onCreated(pattern);
    } catch (error) {
      setProblem(errorText(error));
      setBusy(false);
    }
  };
  // The dialog lives in the page body, outside the draft form.
  return createPortal(<div lang={deskLocale}><Modal title={t("Create pattern")} closeLabel={t("Close")} onClose={onClose} className="ps-create-pattern"
    footer={<>
      <button type="button" className="rc-button" onClick={onClose}>{t("Cancel")}</button>
      <button type="button" className="rc-button rc-button-primary" disabled={!ready} onClick={() => void create()}>{t("Create pattern")}</button>
    </>}>
    <div className="ps-create-pattern-fields">
      <label htmlFor={`${id}-title`}>{t("Pattern name")}</label>
      <input id={`${id}-title`} value={title} maxLength={patternTitleLimit} required aria-describedby={`${id}-help`}
        onChange={event => setTitle(event.target.value)} onKeyDown={event => { if (event.key === "Enter") { event.preventDefault(); void create(); } }}/>
      <p id={`${id}-help`} className="ps-muted">{t("Everyone who edits articles on this site can insert the pattern. Inserting it copies the blocks.")}</p>
      <fieldset>
        <legend>{t("Blocks in the pattern")}</legend>
        <ul className="ps-create-pattern-blocks">
          {candidates.map(candidate => <li key={candidate.id}>
            <label className="ps-checkbox">
              <input type="checkbox" checked={chosen.has(candidate.id)} onChange={event => {
                const next = new Set(chosen);
                if (event.target.checked) next.add(candidate.id);
                else next.delete(candidate.id);
                setChosen(next);
              }}/>
              <BlockIcon name={candidate.icon} size={16}/>
              <span>{t("Block {number}: {type}", {number: candidate.number, type: candidate.label})}</span>
              {candidate.excerpt && <span className="ps-muted">{candidate.excerpt}</span>}
            </label>
          </li>)}
        </ul>
      </fieldset>
      <p className="ps-muted">{t("Flexible rows, WordPress source, extension blocks and images without a chosen version cannot be part of a pattern.")}</p>
      {tooMany && <p role="alert">{t("A pattern can hold at most {count} blocks.", {count: patternBlockLimit})}</p>}
      {problem && <p role="alert">{t("Could not create the pattern.")} <span lang="en">{problem}</span></p>}
    </div>
  </Modal></div>, document.body);
}
