# Write and publish: an illustrated guide

Use these screenshots alongside the
[article-writing chapter](locales/en/writing.articles.json). They show the current
Desk with invented article content. Your site's fields, available actions and
language editions depend on its content types and your permissions.

## Find the article and its language edition

![English article editor with the Article languages chooser above the title and the Publish panel on the right.](assets/images/article-editor-english.png)

The **Article languages** chooser opens a linked edition without filling the
editor with language tabs. Its selected label shows which edition you are
editing and that edition's publication state. Missing editions appear under
**Add translation** when you have permission to create them.

In this example, “How to read a seed packet” has a saved draft and an older public
revision. **Unpublished changes** means readers still see the selected public
revision. **Create preview link** lets an editor inspect a saved draft before
publishing it. Save unsaved edits before creating the preview.

```mermaid
flowchart LR
    Browser[Edits in this browser] -->|Save draft| Draft[New saved revision]
    Draft -->|Create preview link| Preview[Preview of that revision]
    Draft -->|Publish| Public[Revision readers see]
```

If the article has entered editorial review, approval must cover the exact
revision being published or scheduled. Previewing or approving a revision does
not publish it.

## Schedule the intended revision

![Publish panel with Schedule publication expanded, a scheduled action, publication date, time zone, optional end time and Schedule button.](assets/images/article-scheduling-english.png)

Expand **Schedule publication**, choose the action and set its time. Check the
displayed time zone before choosing **Schedule**. The screenshot's date is an
example, and the date-entry appearance follows the browser's locale settings.

A scheduled action identifies an exact saved revision. Saving a newer draft
does not silently replace that revision in the schedule. If the newer text is
the intended release, update the scheduled action explicitly. A repeated local
time during a clock change needs an explicit occurrence; a skipped time is not
a valid scheduling instant.

## Compare an earlier version before restoring it

![Revision history comparing revision 3 with the saved draft, showing their titles, body changes and Restore revision 3 as new draft.](assets/images/article-revision-comparison.png)

Open **Revision history** and select the saved version to compare. Expand a
changed body or custom-field section to inspect the difference. Here the older
title is “Reading seed packets” and the current saved title is “How to read a
seed packet”.

**Restore revision 3 as new draft** creates a new draft from the earlier content.
It leaves publication as a separate decision. Review the restored draft, then
publish or schedule it when ready.

## Continue on a narrow screen

![The English article editor on a narrow mobile viewport, with the language chooser above the title and editing controls below.](assets/images/article-editor-english-mobile.png)

The edition chooser stays compact on mobile. The Desk's interface language and
the article's content language are separate choices: changing the interface
language does not create or publish an article translation. Open the intended
edition and check its state before editing.

For code and configuration rather than editorial actions, use the
[development examples](examples/development.md),
[operator examples](examples/operations.md), and
[documentation import walkthrough](examples/documentation.md).
