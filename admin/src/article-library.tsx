import {Button, Chip, DataTable, Field, Input, Select} from "@rcooler/react-ui";
import type {Column} from "@rcooler/react-ui";
import type {FormEvent} from "react";
import type {ArticleSummary, ContentType} from "./api";
import {DeskIcon} from "./desk-icons";
import {useDeskLanguage, useMessages} from "./desk-language";
import {displayedArticleCount, workspaceMessages} from "./workspace-messages";
import {articleLibraryMessages} from "./article-library-messages";

interface LibraryProps {
  types: ContentType[];
  items: ArticleSummary[];
  currentID?: string;
  next: string;
  pending: boolean;
  problem?: {detail: string; more: boolean};
  searchText: string;
  typeKey: string;
  filtered: boolean;
  canEdit?: boolean;
  publicOrigin?: string;
  onText: (value: string) => void;
  onSearch: (value: string) => void;
  onType: (value: string) => void;
  onMore: () => void;
  onOpen: (id: string) => void;
  onNew?: () => void;
  onReturn?: () => void;
  onRefresh?: () => void;
  onTrash?: () => void;
}

export function ArticleLibrary(props: LibraryProps) {
  const {locale} = useDeskLanguage();
  const t = useMessages(workspaceMessages);
  const text = useMessages(articleLibraryMessages);
  const typesByID = new Map(props.types.map(type => [type.type_id, type.label]));
  const typeOptions = new Map(props.types.map(type => [type.key, type.label]));
  const typeLabel = (item: ArticleSummary) => typesByID.get(item.type_id) ?? item.type_key ?? "—";
  const status = (item: ArticleSummary) => t(item.visibility === "public" ? "Published" : item.visibility === "private" ? "Private" : "Draft");
  const submit = (event: FormEvent) => {event.preventDefault();props.onSearch(props.searchText);};
  const publicLink = (item: ArticleSummary) => {
    if (!props.publicOrigin || !/^https?:\/\//i.test(props.publicOrigin) || item.visibility !== "public" ||
      !item.published_revision || !item.path?.startsWith("/") || item.path.startsWith("//")) return undefined;
    try {return new URL(item.path.split("/").map(encodeURIComponent).join("/"),props.publicOrigin).href;}
    catch {return undefined;}
  };
  const columns: Column<ArticleSummary>[] = [
    {key:"title",header:t("Title"),sortValue:item => item.title,render:item => {
      const link = publicLink(item);
      const path = item.published_revision && item.path && /^\/(?!\/)[^\\\u0000-\u001f]*$/.test(item.path) ? item.path : undefined;
      return <div className="ps-library-title">
        <button className="ps-list-item" aria-current={props.currentID === item.content_id ? "true" : undefined}
          type="button" onClick={() => props.onOpen(item.content_id)}>
          <strong lang={item.title ? item.locale : undefined}>{item.title || t("Untitled article")}</strong>
        </button>
        <small className="ps-mobile-meta">{typeLabel(item)} · <bdi>{item.locale}</bdi></small>
        <div className="ps-library-row-actions">
          <button type="button" onClick={() => props.onOpen(item.content_id)}>{text(props.canEdit ? "Edit" : "View draft")}</button>
          {link && <a href={link} target="_blank" rel="noopener noreferrer">{text("View live")}<span className="visually-hidden"> · {item.title || t("Untitled article")}</span></a>}
          {path && <span className="ps-library-path ps-muted">{path}</span>}
        </div>
      </div>;
    }},
    {key:"type",header:t("Content type"),sortValue:typeLabel,render:typeLabel,className:"ps-library-type"},
    {key:"locale",header:t("Language"),sortValue:item => item.locale,render:item => <bdi>{item.locale}</bdi>,className:"ps-library-locale"},
    {key:"state",header:t("Status"),sortValue:status,render:item =>
      <div className="ps-library-state">
        <Chip className={"badge rounded-pill ps-article-status ps-status-"+(item.visibility || "draft")}>{status(item)}</Chip>
        {!!item.published_revision && item.draft_revision>item.published_revision && <small>{t("Unpublished changes")}</small>}
      </div>},
  ];
  return <section className="ps-article-library" aria-label={t("Articles")}>
    <header className="ps-page-heading">
      <div className="ps-library-heading-actions"><h1>{t("Articles")}</h1>
        {props.onNew && <Button className="ps-primary" onClick={props.onNew}><DeskIcon name="plus" size={16}/>{t("New article")}</Button>}
      </div>
      {props.onReturn && <Button onClick={props.onReturn}>{t("Return to editor")}</Button>}
    </header>
    <div className="ps-library-toolbar">
      <div className="ps-library-filter-group">
        <Field label={t("Content type")}>{control =>
          <Select {...control} className="form-select" value={props.typeKey} onChange={event => props.onType(event.target.value)}>
            <option value="">{t("All content types")}</option>
            {[...typeOptions].map(([key,label]) => <option key={key} value={key}>{label}</option>)}
          </Select>}
        </Field>
        {props.onRefresh && <Button disabled={props.pending} onClick={props.onRefresh}>{text("Refresh articles")}</Button>}
      </div>
      <form className="ps-library-search" role="search" onSubmit={submit}>
        <Field label={text("Search articles")} className="ps-search-field">{control => <div className="input-group">
          <Input {...control} className="form-control" type="search" value={props.searchText} onChange={event => props.onText(event.target.value)}/>
          <Button type="submit">{t("Search")}</Button>
        </div>}</Field>
        {(props.filtered || props.searchText) && <Button className="ps-quiet" onClick={() => {props.onText("");props.onSearch("");}}>{t("Clear search")}</Button>}
      </form>
    </div>
    <div className="ps-library-list-heading">
      <nav className="ps-library-views" aria-label={text("Article views")}>
        <span aria-current="page">{t("All articles")}</span>
        {props.onTrash && <button type="button" onClick={props.onTrash}>{t("Trash")}</button>}
      </nav>
      <p className="ps-muted" role="status">{props.pending ? t("Loading articles…") : props.items.length ?
        <>{displayedArticleCount(locale,props.items.length)}{props.next && <span> · {text("More available")}</span>}</> :
        !props.problem && (props.filtered || props.typeKey ? text("No matching articles.") : t("No articles yet."))}</p>
    </div>
    {props.problem && <div className="alert ps-notice" role="alert">
      <p>{t(props.problem.more ? "Could not load more articles." : "Could not load articles.")} <span lang="en">{props.problem.detail}</span></p>
      {(props.problem.more || props.onRefresh) && <Button disabled={props.pending} onClick={props.problem.more ? props.onMore : props.onRefresh}>{text("Retry")}</Button>}
    </div>}
    {(props.items.length>0 || !props.pending && !props.problem) && <div className="card ps-library-card">
      {props.items.length>0 ? <div className="ps-library-table">
        <DataTable rows={props.items} columns={columns} rowKey={item => item.content_id} locale={locale} empty={null}/>
      </div> : !props.pending && !props.problem && <div className="ps-library-empty"><p>{text(props.filtered || props.typeKey ?
        "Try another search or content type." : props.onNew ? "Use New article to write your first draft." : "No articles are available with your access.")}</p></div>}
    </div>}
    {props.next && !props.problem && <div className="ps-library-footer"><Button disabled={props.pending} onClick={props.onMore}>{t("Load more")}</Button></div>}
  </section>;
}
