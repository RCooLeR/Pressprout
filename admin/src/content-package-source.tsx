import {useMessages} from "./desk-language";
import {defineMessages} from "./desk-language-packs";

const screenMessages = defineMessages("content-package-source#screen", [
  "Import content from another site or repository. Review changes before applying drafts.",
  "Repository source",
  "Source site",
]);

export interface RepositorySource {kind: "repository"; id: string;}
export interface PackageSource {source_site_id?: string; source?: RepositorySource;}

export function supportedPackageSource(value: {version: number; source?: unknown; source_site_id?: unknown}): boolean {
  if (value.version === 1 || value.version === 2) return value.source === undefined;
  if (value.version !== 3 || Object.hasOwn(value, "source_site_id")) return false;
  const source = value.source;
  if (!source || typeof source !== "object" || Array.isArray(source)) return false;
  const fields = source as Record<string, unknown>;
  return Object.keys(fields).length === 2 && fields.kind === "repository" && typeof fields.id === "string" &&
    /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i.test(fields.id) &&
    fields.id !== "00000000-0000-0000-0000-000000000000";
}

export function ContentPackageIntroduction() {
  const t = useMessages(screenMessages);
  return <p className="ps-muted">{t("Import content from another site or repository. Review changes before applying drafts.")}</p>;
}

export function ContentPackageSource({value}: {value: PackageSource;}) {
  const t = useMessages(screenMessages);
  const repository = value.source?.kind === "repository";
  const id = repository ? value.source?.id : value.source_site_id;
  if (!id) return null;
  return <p className="ps-package-source">{repository ? t("Repository source") : t("Source site")}: <bdi dir="ltr"><code>{id}</code></bdi></p>;
}
