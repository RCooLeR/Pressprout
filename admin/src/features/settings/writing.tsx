import {FormActions, FormTable, FormTableRow, Notice, PostBox, ScreenHeader, Switch} from "@rcooler/react-admin";
import {errorText} from "../../api";
import {useDeskLanguage, useMessages} from "../../desk-language";
import {useAdminPatternLabels} from "../../desk/admin-pattern-labels";
import {editingPath, isVersionConflict, settingsRequest} from "./settings-api";
import type {EditingSettings} from "./settings-api";
import {settingsMessages} from "./settings-messages";
import {useVersionedForm} from "./ui/use-versioned-form";

type Draft = {exclusive: boolean};
const toDraft = (saved: EditingSettings): Draft => ({exclusive: saved.exclusive_editing});
const fingerprint = (draft: Draft) => String(draft.exclusive);
const request = settingsRequest<EditingSettings>(editingPath);

// Writing settings: how editors share an article. Without exclusive editing they see each other,
// hold the places they type in and merge each other's saved revisions; with it, one editor at a
// time changes an article and the server refuses other accounts' saves.
export function WritingSettings({onDirty, onBusy}: {onDirty: (dirty: boolean) => void; onBusy: (busy: boolean) => void}) {
  const t = useMessages(settingsMessages);
  const {locale} = useDeskLanguage();
  const labels = useAdminPatternLabels();
  const form = useVersionedForm<EditingSettings, Draft>({request, toDraft, fingerprint, onDirty, onBusy, isConflict: isVersionConflict});
  const {draft, latest, outcome} = form;

  return <main id="main" className="ps-main ps-settings-screen" lang={locale}>
    <ScreenHeader title={t("Writing settings")}>
      {outcome?.saved && <Notice tone="success" dismissLabel={labels.dismiss} onDismiss={form.clearOutcome}>{t("Settings saved.")}</Notice>}
      {outcome && !outcome.saved && <Notice tone="error">{t("Could not save these settings.")} <span lang="en">{errorText(outcome.error)}</span></Notice>}
      {form.loadFailed && <Notice tone="error">
        <p>{t("Could not load these settings.")}</p>
        <button type="button" className="rc-button" onClick={form.retry}>{t("Retry")}</button>
      </Notice>}
      {form.conflict && <Notice tone="warning">
        <p>{t("These settings changed elsewhere. Your edits are still here.")}</p>
        {!latest && <button type="button" className="rc-button" disabled={form.pending} onClick={() => void form.review()}>{t("Review saved settings")}</button>}
      </Notice>}
    </ScreenHeader>
    {!draft && !form.loadFailed && <p role="status">{t("Loading settings…")}</p>}
    {draft && <form onSubmit={event => {
      event.preventDefault();
      if (form.dirty) void form.save(current => ({exclusive_editing: current.exclusive}));
    }}>
      <FormTable>
        <FormTableRow label={t("Exclusive editing")}
          description={t("One editor at a time changes an article. The server refuses saves from other accounts, integration keys and agents while that editor has it open; others can take over.")}>
          {control => <Switch {...control} checked={draft.exclusive} disabled={form.pending} onText={t("On")} offText={t("Off")}
            onChange={checked => form.setDraft(previous => previous && {...previous, exclusive: checked})}/>}
        </FormTableRow>
        <FormTableRow label={t("Shared editing")}>
          {() => <p className="ps-settings-fact">{t("Editors who open the same article see each other and the places they are editing. A revision one of them saves merges into the others' drafts; where both changed the same place, the editor chooses.")}</p>}
        </FormTableRow>
      </FormTable>
      <FormActions>
        <button type="submit" className="ps-primary btn btn-primary" disabled={form.pending || !form.dirty || form.conflict}>{t("Save changes")}</button>
      </FormActions>
    </form>}
    {form.conflict && latest && <PostBox title={t("Latest saved settings")} className="ps-settings-latest">
      <p>{t("Exclusive editing: {state}", {state: latest.exclusive_editing ? t("On") : t("Off")})}</p>
      <div className="ps-actions">
        <button type="button" className="rc-button" onClick={() => form.keepMine()}>{t("Keep my changes")}</button>
        <button type="button" className="rc-button" onClick={form.takeLatest}>{t("Use saved settings")}</button>
      </div>
    </PostBox>}
  </main>;
}
