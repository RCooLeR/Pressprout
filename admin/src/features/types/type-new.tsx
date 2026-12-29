// Add new type: 3-step guided wizard (Identity & URLs -> Menu Icon & Editor Boxes -> Review & Create).
// Registers the type via POST /types, saves its optional settings (clean archive slug, menu icon,
// supported editor boxes), and opens the field group builder.
import {useEffect, useState} from "react";
import {FieldGroupEditor} from "./builder/field-group-editor";
import {FormTable, FormTableRow, Notice, ScreenHeader} from "@rcooler/react-admin";
import {api, errorText} from "../../api";
import type {ContentType, Field, SchemaFieldGroup, TypeSchema, TypeSettings} from "../../api";
import {newID} from "../../blocks";
import {DeskIcon} from "../../desk-icons";
import type {DeskIconName} from "../../desk-icons";
import {useDeskLanguage, useMessages} from "../../desk-language";
import {deskHref, navigate} from "../../desk/router";
import {typeMenuIcons} from "./type-menu";
import {groupPath, readTypeSettings, saveTypeSettings, typeSupports} from "./types-api";
import type {TypeSupport} from "./types-api";
import {typesMessages} from "./types-messages";

const supportLabels: Record<TypeSupport, keyof typeof typesMessages> = {
  editor: "Body editor",
  featured_image: "Featured image",
  categories: "Categories",
  tags: "Tags",
  seo: "SEO",
  discussion: "Discussion",
};

function slugifyKey(label: string): string {
  return label
    .toLowerCase()
    .normalize("NFKD")
    .replace(/[\u0300-\u036f]/g, "")
    .replace(/[^a-z0-9]+/g, "_")
    .replace(/^_+|_+$/g, "")
    .slice(0, 64);
}

export function TypeNewScreen({types, reloadTypes, onDirty}: {types?: readonly ContentType[]; reloadTypes: () => void; onDirty: (dirty: boolean) => void}) {
  const t = useMessages(typesMessages);
  const {locale} = useDeskLanguage();
  const [step, setStep] = useState<1 | 2 | 3>(1);
  const [label, setLabel] = useState("");
  const [namespace, setNamespace] = useState("site");
  const [key, setKey] = useState("");
  const [keyTouched, setKeyTouched] = useState(false);
  const [cleanArchive, setCleanArchive] = useState(true);
  const [archiveSlug, setArchiveSlug] = useState("");
  const [slugTouched, setSlugTouched] = useState(false);
  const [menuIcon, setMenuIcon] = useState<DeskIconName>("articles");
  const [supports, setSupports] = useState<TypeSupport[]>([...typeSupports]);
  const [busy, setBusy] = useState(false);
  const [problem, setProblem] = useState("");

  const [typeID] = useState(() => newID());
  const [registered, setRegistered] = useState(false);
  const [fieldsDirty, setFieldsDirty] = useState(false);
  const dirty = fieldsDirty || Boolean(label.trim() || key.trim());
  useEffect(() => { onDirty(dirty); return () => onDirty(false); }, [dirty, onDirty]);

  const effectiveSlug = (slugTouched ? archiveSlug : key.replace(/_/g, "-")).trim();
  const step1Valid = Boolean(label.trim() && namespace.trim() && key.trim());

  const onLabelChange = (nextLabel: string) => {
    setLabel(nextLabel);
    if (!keyTouched) {
      const auto = slugifyKey(nextLabel);
      setKey(auto);
      if (!slugTouched) setArchiveSlug(auto.replace(/_/g, "-"));
    }
  };

  const toggleSupport = (box: TypeSupport) => {
    setSupports(previous => previous.includes(box) ? previous.filter(item => item !== box) : [...previous, box]);
  };

  const create = async (fields: Field[] = [], groups: SchemaFieldGroup[] = []) => {
    if (!step1Valid || busy) return;
    setBusy(true);
    setProblem("");
    try {
      if (!registered) {
        await api<TypeSchema>("/types", "POST", {
          type_id: typeID, label: label.trim(), namespace: namespace.trim(), key: key.trim(),
          fields, groups: groups.length ? groups : undefined,
        });
        setRegistered(true);
      }
      const settings: TypeSettings = {};
      if (menuIcon !== "articles") settings.menu_icon = menuIcon;
      if (cleanArchive && effectiveSlug) settings.archive_slug = effectiveSlug;
      if (supports.length < typeSupports.length) settings.supports = supports;
      if (Object.keys(settings).length > 0) {
        const current = await readTypeSettings(typeID);
        await saveTypeSettings(typeID, current.version, {...current.settings, ...settings});
      }
      onDirty(false);
      reloadTypes();
      navigate(deskHref(groupPath({location: "type", key: typeID}), {created: 1}), {force: true});
    } catch (error) {
      setStep(3);
      setProblem(errorText(error));
    } finally {
      setBusy(false);
    }
  };

  const steps: {id: 1 | 2 | 3; label: string}[] = [
    {id: 1, label: t("Identity & URLs")},
    {id: 2, label: t("Icon & editor boxes")},
    {id: 3, label: t("Review & create")},
  ];

  return <main className="ps-main ps-types" id="main" lang={locale}>
    <ScreenHeader title={t("Add new type")}>
      <p className="ps-muted">{t("The namespace and key name the type's public archive and cannot change later.")}</p>
      {problem && <Notice tone="error">{registered && <p>{t("Type created. Settings were not saved.")}</p>}<span lang="en">{problem}</span></Notice>}
    </ScreenHeader>
    <div className="ps-wizard">
      <ol className="ps-wizard-steps" aria-label={t("Add new type")}>
        {steps.map(item => <li key={item.id}>
          <button type="button"
            className={`ps-wizard-step${step === item.id ? " is-active" : step > item.id ? " is-done" : ""}`}
            aria-current={step === item.id ? "step" : undefined}
            disabled={busy || (item.id > 1 && !step1Valid)}
            onClick={() => setStep(item.id)}>
            <span className="ps-wizard-step-num" aria-hidden="true">{item.id}</span>
            <span>{item.label}</span>
          </button>
        </li>)}
      </ol>

      <form onSubmit={event => {
        event.preventDefault();
        if (step < 3) setStep((step + 1) as 2 | 3);
      }}>
        {step === 1 && <FormTable>
          <FormTableRow label={t("Type label")}>
            {control => <input {...control} className="form-control" required maxLength={255} value={label} disabled={busy || registered}
              placeholder="Case study" onChange={event => onLabelChange(event.target.value)}/>}
          </FormTableRow>
          <FormTableRow label={t("Type key")}>
            {control => <input {...control} className="form-control" required maxLength={64} spellCheck={false} value={key} disabled={busy || registered}
              placeholder="case_study" onChange={event => { setKeyTouched(true); setKey(event.target.value); }}/>}
          </FormTableRow>
          <FormTableRow label={t("Namespace")}>
            {control => <input {...control} className="form-control" required maxLength={64} spellCheck={false} value={namespace} disabled={busy || registered}
              onChange={event => setNamespace(event.target.value)}/>}
          </FormTableRow>
          <FormTableRow label={t("Clean archive URL")}
            description={t("Use a clean public archive path such as /{slug} instead of the legacy /_pressprout/ address.", {slug: effectiveSlug || "items"})}>
            {control => <div className="ps-users-stack">
              <label className="ps-settings-check">
                <input type="checkbox" className="form-check-input" checked={cleanArchive} disabled={busy}
                  onChange={event => setCleanArchive(event.target.checked)}/>
                <span>{t("Clean archive URL")}</span>
              </label>
              {cleanArchive && <div className="ps-settings-prefixed">
                <span className="ps-settings-prefix" aria-hidden="true">/</span>
                <input {...control} className="form-control ps-settings-slug" spellCheck={false} value={effectiveSlug} disabled={busy}
                  placeholder="case-studies" onChange={event => { setSlugTouched(true); setArchiveSlug(event.target.value.trim()); }}/>
              </div>}
            </div>}
          </FormTableRow>
        </FormTable>}

        {step === 2 && <FormTable>
          <FormTableRow label={t("Menu icon")} group>
            {() => <div className="ps-wizard-icons">
              {typeMenuIcons.map(([iconName, iconLabel]) => <button key={iconName} type="button" className="ps-wizard-icon-choice"
                aria-pressed={menuIcon === iconName} disabled={busy} onClick={() => setMenuIcon(iconName)}>
                <DeskIcon name={iconName} size={16}/>
                <span>{t(iconLabel)}</span>
              </button>)}
            </div>}
          </FormTableRow>
          <FormTableRow label={t("Editor boxes")} description={t("Choose which editor boxes appear when writing articles of this type.")} group>
            {() => <div className="ps-wizard-checks">
              {typeSupports.map(box => <label key={box}>
                <input type="checkbox" className="form-check-input" checked={supports.includes(box)} disabled={busy}
                  onChange={() => toggleSupport(box)}/>
                <span>{t(supportLabels[box])}</span>
              </label>)}
            </div>}
          </FormTableRow>
        </FormTable>}

        {step === 3 && <dl className="ps-wizard-summary">
          <dt>{t("Type label")}</dt>
          <dd><span className="ps-inline-icon-heading"><DeskIcon name={menuIcon} size={16}/><strong>{label.trim()}</strong></span></dd>
          <dt>{t("Key")}</dt>
          <dd><code>{namespace.trim()}/{key.trim()}</code></dd>
          <dt>{t("Archive URL")}</dt>
          <dd><code>{cleanArchive && effectiveSlug ? `/${effectiveSlug}` : `/_pressprout/{locale}/archive/${namespace.trim()}/${key.trim()}`}</code></dd>
          <dt>{t("Editor boxes")}</dt>
          <dd>{supports.map(box => t(supportLabels[box])).join(", ") || t("None")}</dd>
        </dl>}

        <div className="ps-wizard-actions">
          {step > 1 && <button type="button" className="rc-button" disabled={busy} onClick={() => setStep((step - 1) as 1 | 2)}>{t("Back")}</button>}
          {step < 3 ? <>
            <button type="submit" className="ps-primary btn btn-primary" disabled={busy || !step1Valid}>{t("Next step")}</button>
            {step === 1 && !registered && !fieldsDirty && <button type="button" className="rc-button" disabled={busy || !step1Valid} onClick={() => void create()}>{t("Create type")}</button>}
          </> : registered && <button type="button" className="ps-primary btn btn-primary" disabled={busy} onClick={() => void create()}>
            {t("Retry settings")}
          </button>}
        </div>
      </form>
      {step !== 3 && !registered && <p className="ps-muted">{t("Design required fields before creating the type. A field that is added later can only be needed to publish.")}</p>}
    </div>
    {!registered && <div hidden={step !== 3}>
      <FieldGroupEditor group={{location: "type", key: typeID}} types={types} registration={{title: label.trim(), busy, create}} onDirty={setFieldsDirty}/>
    </div>}
  </main>;
}
