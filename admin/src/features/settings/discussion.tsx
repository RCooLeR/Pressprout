import {FormActions, FormTable, FormTableRow, Notice, PostBox, ScreenHeader} from "@rcooler/react-admin";
import {errorText} from "../../api";
import {useDeskLanguage, useMessages} from "../../desk-language";
import {useAdminPatternLabels} from "../../desk/admin-pattern-labels";
import {discussionPath, isVersionConflict, settingsRequest} from "./settings-api";
import type {DiscussionPolicy} from "./settings-api";
import {settingsMessages} from "./settings-messages";
import {useVersionedForm} from "./ui/use-versioned-form";

type Draft = {client: string; site: string};
const toDraft = (saved: DiscussionPolicy): Draft => ({client: String(saved.client_limit), site: String(saved.site_limit)});
const fingerprint = (draft: Draft) => `${draft.client}/${draft.site}`;
const whole = (value: string) => /^[1-9][0-9]{0,5}$/.test(value) ? Number(value) : NaN;
const request = settingsRequest<DiscussionPolicy>(discussionPath);

// Discussion settings: the site-wide limits on accepted visitor comments, the policy the
// `discussion limits` command edits. Comments open or close per article, in its Discussion box.
export function DiscussionSettings({onDirty, onBusy}: {onDirty: (dirty: boolean) => void; onBusy: (busy: boolean) => void}) {
  const t = useMessages(settingsMessages);
  const {locale} = useDeskLanguage();
  const labels = useAdminPatternLabels();
  const form = useVersionedForm<DiscussionPolicy, Draft>({request, toDraft, fingerprint, onDirty, onBusy, isConflict: isVersionConflict});
  const {draft, latest, outcome} = form;
  const client = draft ? whole(draft.client) : NaN, site = draft ? whole(draft.site) : NaN;
  const clientValid = client >= 1 && client <= 255;
  const siteValid = site >= (clientValid ? client : 1) && site <= 100000;
  const format = new Intl.NumberFormat(locale);

  return <main id="main" className="ps-main ps-settings-screen" lang={locale}>
    <ScreenHeader title={t("Discussion settings")}>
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
      if (clientValid && siteValid && form.dirty) void form.save(() => ({client_limit: client, site_limit: site}));
    }}>
      <FormTable>
        <FormTableRow label={t("Comments per visitor group")}
          description={t("Accepted comments in a ten-minute window, from 1 to 255. Visitors share 4,096 anonymous groups.")}
          error={clientValid ? undefined : <span role="status">{t("Enter a whole number from 1 to 255.")}</span>}>
          {control => <input {...control} className="form-control ps-settings-number" type="text" inputMode="numeric" value={draft.client}
            disabled={form.pending} onChange={event => form.setDraft(previous => previous && {...previous, client: event.target.value.trim()})}/>}
        </FormTableRow>
        <FormTableRow label={t("Comments across the site")}
          description={t("Accepted comments from all visitors in a ten-minute window, from the group limit up to 100,000.")}
          error={siteValid ? undefined : <span role="status">{t("Enter a whole number from the group limit up to 100,000.")}</span>}>
          {control => <input {...control} className="form-control ps-settings-number" type="text" inputMode="numeric" value={draft.site}
            disabled={form.pending} onChange={event => form.setDraft(previous => previous && {...previous, site: event.target.value.trim()})}/>}
        </FormTableRow>
        <FormTableRow label={t("Visitor comments")}>
          {() => <p className="ps-settings-fact">{t("New articles start with comments closed. Open comments for an article in its Discussion box.")}</p>}
        </FormTableRow>
        <FormTableRow label={t("Comment moderation")}>
          {() => <p className="ps-settings-fact">{t("New comments wait in the Pending filter of the article's Discussion box until someone approves them.")}</p>}
        </FormTableRow>
      </FormTable>
      <p className="ps-settings-note">{t("Changes apply at once on every server and keep the current window's counts.")}</p>
      <FormActions>
        <button type="submit" className="ps-primary btn btn-primary" disabled={form.pending || !form.dirty || !clientValid || !siteValid || form.conflict}>{t("Save changes")}</button>
      </FormActions>
    </form>}
    {form.conflict && latest && <PostBox title={t("Latest saved settings")} className="ps-settings-latest">
      <p>{t("Comments per group: {client} · across the site: {site}", {client: format.format(latest.client_limit), site: format.format(latest.site_limit)})}</p>
      <div className="ps-actions">
        <button type="button" className="rc-button" onClick={() => form.keepMine()}>{t("Keep my changes")}</button>
        <button type="button" className="rc-button" onClick={form.takeLatest}>{t("Use saved settings")}</button>
      </div>
    </PostBox>}
  </main>;
}
