# Theme compatibility and preflight

Theme releases remain immutable. Each release declares `theme_api` and may also declare the specific additive contracts its templates need in `requires`:

```json
{
  "id": "example.journal",
  "version": "1.0.0",
  "theme_api": "1.0.0",
  "requires": ["content.translations", "design.tokens"]
}
```

The API version retains its existing exact-version and range semantics. Existing manifests without `requires` remain valid. A capability requirement is a compatibility check, not a request to enable services or grant permission. Unknown, repeated or differently cased names fail validation. Older hosts that do not understand `requires` reject the manifest as an unknown member.

A release can also list `module:<id>`, such as `module:forms`, when it cannot work without a [built-in module](themes-and-modules.md#built-in-modules). Activating it is refused while that module is off, and turning the module off is refused while the theme is active. An unknown module ID fails validation. This is the one requirement that depends on the site's state.

Run `pressprout theme capabilities` to discover this executable's theme API version and supported capabilities:

| Capability | Contract |
| --- | --- |
| `content.fields` | Public custom field presentation in `.Content.Fields`. |
| `content.translations` | Native published language links in `.Content.Translations`. |
| `design.tokens` | Typed manifest design tokens and their generated stylesheet. |
| `navigation.locations` | Managed navigation declarations and named locations. |
| `navigation.render` | Escaped nested menu HTML with `renderNavigation .Navigation LABEL`. |
| `template.layouts` | Named article layouts with author-facing labels. |
| `template.site-sections` | Site section layout families (`section_layouts`), token sets (`token_sets`) and the `.SiteSection`, `.PageTree` and `.TokensURL` presentation data ([site sections](themes-and-modules.md#site-sections)). |

Declare the capabilities your theme depends on. A child inherits every requirement from its exact parent closure; it cannot remove a parent's requirement. Release reports contain the sorted, deduplicated effective list. A capability does not guarantee that a site has populated a field, published another language or assigned a menu. Templates still handle those empty states.

Shared partials can call `renderNavigation .Navigation (t .Locale "menu.label")`
to render the complete prepared menu, including nested groups, link titles and
safe new-tab relations. The helper emits a labeled `nav` with nested lists and
omits empty menus. Declare `navigation.render` and the entry's menu location;
the helper does not query or authorize content. Its HTML is contextually escaped
and uses the ordinary page output limit. Shared partials remain nonrecursive.

## Inspect before installing

```text
pressprout theme inspect --source ./themes/journal --themes-dir ./installed-themes
```

This command reads the prepared source and verifies package limits, asset declarations and checksums, required capabilities, exact installed parents and template compilation. It returns the candidate release digest, effective requirements, exact parent digests and whether the identical release is already installed. A conflicting installed release with the same ID and version fails inspection.

Inspection does not create the repository, write generated assets into source, install a release, access the database or activate a site theme. Install required parents first. For a package without parents, the repository directory may not exist yet.

The report describes bytes observed during the command. It does not reserve an identity, pin an editable source directory or establish publisher authenticity. Keep the prepared artifact unchanged, then use `theme install --source` to validate it again and install its immutable bytes. Finally use `theme activate` with the current site generation; activation retains its existing concurrency and rollback checks. A successful preflight does not replace publication, language, RTL or browser testing of a theme.
