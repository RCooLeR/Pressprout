# Editorial & Publishing Guide

The Pressprout Publishing Desk (`/admin/`) is built for fast, calm, mistake-proof editorial work across teams and languages — with immutable revisions, live collaboration, revision-bound reviews, scheduled publication windows, and built-in media and quality tools.

---

## 1. Navigating the Desk

Every Desk screen has a clean, bookmarkable URL under `/admin/` (`/admin/overview`, `/admin/articles`, `/admin/media`, `/admin/tools/queue`, etc.) and supports **Command Palette (`Ctrl+K` / `Cmd+K`)** for instant jumping between screens and articles.

- **30 Built-in Interface Languages**: Switch **Interface language** from the sign-in screen or header without losing unsaved work. Arabic, Hebrew, and Persian switch to full RTL layouts automatically. Desk language is completely independent of the content language you are editing.

![Articles list in Pressprout Desk](../assets/screenshots/desk-articles-list.png)

---

## 2. Writing & Structuring Content

Pressprout stores every article as a versioned native block tree (`pressprout.blocks` v1) — safe from shortcode breakage and cleanly renderable in both Go templates and the Public Headless API.

![Article editor with block canvas and Publish panel](../assets/screenshots/desk-article-editor.png)

### Visual & Code Editing
- **Visual editor**: Write paragraphs, headings, lists, blockquotes, tables, code blocks, images, embeds, reusable sections, and custom module blocks in one flowing canvas.
- **Code view**: Switch to **Code** to inspect or edit clean supported HTML directly without losing block integrity.
- **Block Patterns & Reusable Sections**: Click **Insert** to drop in pre-built block patterns or approved shared sections.
- **Custom Fields**: Any fields defined on the article's **Content Type** appear cleanly below or beside the body, supporting text, rich text, numbers, booleans, dates, enums, repeatable groups, media/gallery references, and cross-article relationships.
- **Pin a Post**: On built-in Posts, check **Pin this post** to keep it promoted at the top of the language's latest-articles archive and configured blog Page.
- **Excerpt**: Supply a localized plain-text excerpt (up to 16 KiB) for archive cards, search summaries, and RSS/Atom feeds (otherwise Pressprout generates a clean 55-word preview).

---

## 3. Multilingual Editions & Translations

Pressprout links localized versions of an article via a **translation group**, while letting each language maintain its own independent draft, publication state, slug, and schedule:

1. Use the **Article languages** selector at the top of the editor to switch between existing editions or click **Add translation** to create a missing language. An editor whose rights cover some languages is offered those, for every article that the editor can read.
2. Each edition shows its own status badge (*Draft*, *Published*, *Unpublished changes*, *Scheduled*).
3. Custom fields respect their **translation policy**:
   - **`translated`** — independent value per language (e.g. `summary`, `cta_label`).
   - **`shared`** — creates a new shared edition whenever changed; other linked languages keep their current value until an editor adopts the newer shared edition there (e.g. `topic_id`, `price`, `event_date`).
   - **`copy_once`** — copied from the source edition on creation, then editable independently.
   - **`excluded`** — omitted on secondary editions.
4. Track **Translation Source**: Set a source edition so **Content Quality** alerts translators whenever the source revision changes.

---

## 4. Live Collaboration, Recovery & Revisions

### Real-Time Collaboration (`collaboration` module)
- **Presence avatars**: See colleagues currently viewing or editing the same article in the editor header, with inline markers on the exact block or field each editor holds.
- **Field/block locks & Take Over**: Typing holds a block; another editor can explicitly click **Take over** (notifying the previous holder).
- **Live save merge**: When a colleague saves while you have unsaved edits, Pressprout merges non-overlapping block changes automatically and prompts only where both editors changed the same block.
- **Exclusive editing mode**: Turn on **Exclusive editing** under **Settings › Writing** to enforce strict single-editor locking across browsers, integration keys, and AI agents.
- **Proxy note**: Ensure your reverse proxy disables response buffering for `GET /api/v1/content/{id}/live` (SSE stream).

### Crash Recovery & Revision History
- **Browser crash recovery**: Unsaved edits are stored per tab/account in the browser. Reopen the article to compare and recover unsaved changes block-by-block.
- **Immutable Revisions**: Every **Save draft** creates a new numbered revision (`1`, `2`, `3`, …). Open **Revision history** to diff any two revisions (title, body blocks, custom fields) and click **Restore as new draft** without affecting the live published page until you explicitly publish.

---

## 5. Previews, Reviews, Scheduling & Campaigns

```mermaid
flowchart LR
    Edit[Edit in Browser] -->|Save draft| Rev[Immutable Revision N]
    Rev -->|Create preview link| Prev[10-min Script-Free Preview]
    Rev -->|Request review| Review[Editorial Review on Rev N]
    Review -->|Approve| Ready[Approved Rev N]
    Ready -->|Publish or Schedule| Live[Public Edition]
    Live -->|Optional End Time| Withdraw[Auto-Withdraw]
```

- **Private Previews**: Click **Create preview link** to generate a 10-minute, session-bound, script-free preview URL pinned to the exact saved revision and theme generation (requires `--preview-origin`).
- **Editorial Reviews**: Request a review from a colleague. Reviewers inspect the exact submitted snapshot under **Reviews › Assigned to me**, add inline review comments, and **Approve** or **Request changes**. Once an article enters review, publishing or scheduling requires approval for that exact revision.
- **Scheduled Publication Windows**: Expand **Schedule publication** to publish or replace an exact revision at a future date/time (with explicit timezone and DST-transition handling) and optionally set an **End time** to automatically withdraw that edition.
- **Editorial Calendar & Campaigns**: Use **Calendar** to view all upcoming schedules across locales/owners, and **Campaigns** to coordinate multi-article launches together.

---

## 6. Content Types, Taxonomies & Content Quality

- **Content Types (`Content › Content types`)**: Define structured types (e.g. `Documentation`, `Case Study`, `Event`, `Product`) with custom fields, validation rules, conditional visibility, filterable flags, and archive URLs — zero database DDL required.

![Content Types and Custom Fields builder](../assets/screenshots/desk-content-types.png)

- **Taxonomies (`Content › Taxonomies`)**: Use hierarchical Categories and flat Tags. Custom fields describe terms in these two vocabularies. For Events, create a **Locations** category with child categories for cities. Add labels and slugs in each site language, assign the corresponding city to each translated event and link to its category archive. The branch shares the category tree and archives with other content types. Independent vocabularies and separate Locations archives are unavailable.
- **Bulk tags**. Select articles in one language, choose **Add tag to drafts** or **Remove tag from drafts**, then **Apply**. Choose an existing tag and select **Update**. Each changed draft gets a new revision. Live articles keep their published revision. Check any reported conflicts before retrying those rows.
- **Content Quality (`quality` module)**: Automatically flags broken internal links, informative images missing alt text (with an explicit decorative-image toggle), overdue review dates, and stale translations. Content from linked reusable sections is checked in each article that shows it. With the site ID, host ID and public origin configured, run `pressprout quality sweep --actor-id <editor-uuid> --every 1h` to revisit all editions in the account’s scope as deadlines pass and source editions change. For faster checks after draft saves, also run `pressprout quality sweep --actor-id <editor-uuid> --changed-only --every 1m`. The second worker only checks queued drafts. Saving a review date or acknowledging a source immediately updates both policy findings.

---

## 7. Media Library, Rights & Downloads

- **Media Library (`Media`)**: Upload images and files into private storage, generate and approve responsive public renditions (`srcset` / WebP / AVIF-ready sizing), attach localized alt text and captions, and inspect **Where used** across drafts, scheduled revisions, and live pages before replacing an asset.
- **Pictures that are not ready**: An upload is private until its public copy is prepared. When you publish, schedule or approve an article with such pictures, Desk lists them and offers to prepare them.
- **SVG images**: Upload an SVG cover or diagram as it is; there is no need to convert it to PNG first. **Preview image** shows the cleaned copy, and **Prepare public featured image** or **Prepare public inline image** publishes that copy, never the original. Cleaning removes scripts, links, animation, embedded HTML, comments, editor metadata and every reference to another file or site (fonts and style sheets included); a file that cannot be cleaned safely is refused with the reason. Text keeps the font names in the file and renders with the reader's fonts, so convert text to paths when the exact typeface matters. An SVG works as a cover, in an image block and in a gallery, but not as a social card image: link previews use the site's default social image instead. [Details](../storage.md#svg-renditions)
- **Videos**: Upload an MP4 and place it on a page with subtitles and a poster. [Playing a video on a page](#playing-a-video-on-a-page)
- **Media Rights**: Record creator, credit, license, permitted usage, territory, and expiration dates (with revision history and an expiration report).
- **Downloads** stores immutable file versions in private storage. Enable the `downloads` module to make a package from one or more versions.

### Share a permanent download link

1. Open **Downloads › All downloads** and choose the package. For a permanent link, leave the expiry empty and the quotas at zero. A package with a password or required terms is ineligible.
2. In **Public URL**, choose the file version and click **Publish**. Copy the displayed address into the page, email or menu where readers need it. Anyone with the address can download that version without signing in.
3. To replace the file, add the new version, select it and click **Publish** again. The address stays the same. Uploading a new version alone leaves the previous one online.
4. Click **Unpublish** to stop new public requests. Previously issued private grants keep their own rules. Setting a password, requiring terms or adding a quota also withdraws the public link. Removing the restriction does not publish it again.

An expiry date, revocation or loss of the linked article's publication eligibility stops delivery. For controlled access, issue a private grant for up to 24 hours. The server needs `--download-grant-key-file` to issue grants. A public-only site needs only `--private-files-dir` for this module.

### Playing a video on a page

1. Upload the MP4 in **Media** (at most 128 MiB) and play it in its attachment details. It must use H.264 video and AAC audio, the usual export settings for the web.
2. Under **Poster and subtitles** choose an image and add the subtitle files (`.vtt`), one per language. The language comes from a file name such as `film.uk.vtt` and can be changed, as can the name readers see in the player's menu. **Save poster and subtitles** also prepares the poster's public inline image. Both belong to the file, so every page that plays it shows them.
3. Choose **Allow public playback**. Visitors can then also download the original file, including its embedded metadata. A file browsers cannot play is refused with the reason, for example "its video must be H.264, not H.265".
4. Add a **Video** field to the content type or to a flexible layout and enable **Public in themes** on it and on its parent fields. The theme prints it with `renderField` ([Videos in themes](../themes-and-modules.md#videos)).
5. In the article choose the video and publish. The picker lists only videos allowed to play; editors without media access see those shared with them.

The article keeps the version you chose. To use a new cut, upload it as a new version, repeat steps 2 and 3 for it, and choose **Replace video** in the article. **Revoke public playback** stops the video on every page at once, even for someone watching it. Private previews and password-protected pages leave the player out. [Details and limits](../storage.md#public-video)
