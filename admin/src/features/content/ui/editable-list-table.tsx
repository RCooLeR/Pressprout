import {useState} from "react";
import type {ReactNode} from "react";
import {BulkActions, ListSearch, ListViews, Pagination} from "@rcooler/react-admin";
import type {BulkActionsProps, ListColumn, ListSearchProps, ListTableLabels, ListViewsProps, PaginationProps, RowAction} from "@rcooler/react-admin";
import {cx} from "@rcooler/react-ui";
import type {Sort} from "@rcooler/react-ui";

// ListTable from @rcooler/react-admin with two additions the list screens need: an inline
// editor that takes a row's place across every column (quick edit), and a panel row at the top
// of the body (bulk edit). The markup and rc- classes are ListTable's, so admin.css styles it.
// Extraction candidate: these two props belong in ListTable itself.

/** A row action; external links open in a new tab, away from the desk. */
export interface TableRowAction extends RowAction {
  external?: boolean;
}

const defaultLabels: ListTableLabels = {selectAll: "Select all", selectRow: row => `Select ${row}`, showDetails: "Show more details", loading: "Loading…"};

export interface EditableListTableProps<Row> {
  label: string;
  rows: readonly Row[];
  rowKey: (row: Row) => string;
  columns: readonly ListColumn<Row>[];
  rowLabel?: (row: Row) => string;
  hiddenColumns?: ReadonlySet<string>;
  rowActions?: (row: Row) => readonly TableRowAction[];
  rowClassName?: (row: Row) => string | undefined;
  selection?: {selected: ReadonlySet<string>; onChange: (next: ReadonlySet<string>) => void};
  sort?: Sort | null;
  sortHref?: (sort: Sort) => string;
  loading?: boolean;
  empty?: ReactNode;
  problem?: ReactNode;
  labels?: Partial<ListTableLabels>;
  views?: ListViewsProps;
  search?: ListSearchProps;
  bulkActions?: Omit<BulkActionsProps, "selectedCount">;
  filters?: ReactNode;
  pagination?: PaginationProps;
  /** The row being edited inline; its editor replaces it across all columns. */
  editing?: {key: string; render: (row: Row) => ReactNode};
  /** A panel at the top of the table body across all columns, such as a bulk editor. */
  panel?: ReactNode;
  className?: string;
}

function nextSort(sort: Sort | null | undefined, key: string): Sort {
  return sort?.key === key ? {key, direction: sort.direction === "asc" ? "desc" : "asc"} : {key, direction: "asc"};
}

function SortGlyph({direction}: {direction: "asc" | "desc" | undefined}) {
  return <svg className="rc-sort-indicator" viewBox="0 0 24 24" width="12" height="12" fill="none" stroke="currentColor"
    strokeWidth="2.2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
    <path d={direction === "asc" ? "M6 15l6-6 6 6" : direction === "desc" ? "M6 9l6 6 6-6" : "M8 10l4-4 4 4M8 14l4 4 4-4"}/>
  </svg>;
}

function RowActions({actions}: {actions: readonly TableRowAction[]}) {
  if (actions.length === 0) return null;
  return <div className="rc-row-actions">
    {actions.map(action => {
      const className = cx("rc-row-action", action.tone === "danger" && "is-danger");
      return action.href !== undefined && !action.disabled ?
        <a key={action.key} className={className} href={action.href} aria-label={action.ariaLabel} onClick={action.onSelect}
          {...action.external ? {target: "_blank", rel: "noopener noreferrer"} : {}}>{action.label}</a> :
        <button key={action.key} type="button" className={className} aria-label={action.ariaLabel} disabled={action.disabled}
          onClick={action.onSelect}>{action.label}</button>;
    })}
  </div>;
}

export function EditableListTable<Row>(props: EditableListTableProps<Row>) {
  const {rows, rowKey, rowLabel = rowKey, hiddenColumns, rowActions, rowClassName, selection, sort, sortHref, loading = false,
    empty, problem, views, search, bulkActions, filters, pagination, editing, panel, className} = props;
  const labels = {...defaultLabels, ...props.labels};
  const [expanded, setExpanded] = useState<ReadonlySet<string>>(() => new Set());
  const primaryKey = (props.columns.find(column => column.primary) ?? props.columns[0])?.key;
  const columns = props.columns.filter(column => column.key === primaryKey || !hiddenColumns?.has(column.key));
  const keys = rows.map(rowKey);
  const selectedHere = selection ? keys.filter(key => selection.selected.has(key)) : [];
  const allSelected = keys.length > 0 && selectedHere.length === keys.length;
  const someSelected = selectedHere.length > 0 && !allSelected;
  const span = columns.length + (selection ? 1 : 0);

  const toggleAll = () => {
    if (!selection) return;
    const next = new Set(selection.selected);
    for (const key of keys) {
      if (allSelected) next.delete(key);
      else next.add(key);
    }
    selection.onChange(next);
  };
  const toggleRow = (key: string) => {
    if (!selection) return;
    const next = new Set(selection.selected);
    if (next.has(key)) next.delete(key);
    else next.add(key);
    selection.onChange(next);
  };
  const toggleDetails = (key: string) => setExpanded(previous => {
    const next = new Set(previous);
    if (next.has(key)) next.delete(key);
    else next.add(key);
    return next;
  });

  const header = (column: ListColumn<Row>) => {
    const direction = sort?.key === column.key ? sort.direction : undefined;
    const ariaSort = direction === "asc" ? "ascending" : direction === "desc" ? "descending" : undefined;
    const content = column.sortable && sortHref ?
      <a className={cx("rc-sort", direction && "is-sorted")} href={sortHref(nextSort(sort, column.key))}>
        {column.header}<SortGlyph direction={direction}/>
      </a> : column.header;
    return <th key={column.key} scope="col" className={cx(`rc-column-${column.key}`, column.key === primaryKey && "rc-column-primary", column.className)}
      aria-sort={column.sortable ? ariaSort ?? "none" : undefined}>{content}</th>;
  };

  const tablenav = (position: "top" | "bottom") => {
    const showBulk = position === "top" && bulkActions !== undefined && selection !== undefined;
    const showFilters = position === "top" && filters !== undefined;
    if (!showBulk && !showFilters && !pagination) return null;
    return <div className={cx("rc-tablenav", `rc-tablenav-${position}`)}>
      {showBulk && <BulkActions {...bulkActions} selectedCount={selectedHere.length}/>}
      {showFilters && <div className="rc-list-filters">{filters}</div>}
      {pagination && <Pagination {...pagination}/>}
    </div>;
  };

  const row = (item: Row) => {
    const key = rowKey(item);
    if (editing?.key === key) {
      return <tr key={key} className="rc-inline-edit-row"><td colSpan={span}>{editing.render(item)}</td></tr>;
    }
    const open = expanded.has(key);
    return <tr key={key} className={cx(open && "is-expanded", selection?.selected.has(key) && "is-selected", rowClassName?.(item))}>
      {selection && <th scope="row" className="rc-check-column">
        <input type="checkbox" aria-label={labels.selectRow(rowLabel(item))} checked={selection.selected.has(key)} onChange={() => toggleRow(key)}/>
      </th>}
      {columns.map(column => {
        const primary = column.key === primaryKey;
        const name = column.label ?? (typeof column.header === "string" ? column.header : "");
        return <td key={column.key} className={cx(`rc-column-${column.key}`, primary && "rc-column-primary", column.className)}
          data-colname={primary ? undefined : name}>
          {column.render(item)}
          {primary && rowActions && <RowActions actions={rowActions(item)}/>}
          {primary && columns.length > 1 && <button type="button" className="rc-toggle-row" aria-expanded={open} aria-label={labels.showDetails}
            onClick={() => toggleDetails(key)}><SortGlyph direction={open ? "asc" : "desc"}/></button>}
        </td>;
      })}
    </tr>;
  };

  return <div className={cx("rc-list-table-wrap", className)} aria-busy={loading || undefined}>
    {(views || search) && <div className="rc-list-table-top">
      {views && <ListViews {...views}/>}
      {search && <ListSearch {...search}/>}
    </div>}
    {tablenav("top")}
    {problem}
    {loading && rows.length > 0 && <p className="rc-list-table-loading" role="status">{labels.loading}</p>}
    <div className="rc-list-table-scroll">
      <table className="rc-list-table">
        <caption className="rc-visually-hidden">{props.label}</caption>
        <thead>
          <tr>
            {selection && <td className="rc-check-column">
              <input type="checkbox" aria-label={labels.selectAll} checked={allSelected} disabled={keys.length === 0}
                ref={element => { if (element) element.indeterminate = someSelected; }} onChange={toggleAll}/>
            </td>}
            {columns.map(header)}
          </tr>
        </thead>
        <tbody>
          {panel !== undefined && panel !== null && panel !== false &&
            <tr className="rc-inline-edit-row rc-bulk-edit-row"><td colSpan={span}>{panel}</td></tr>}
          {rows.length === 0 ? loading ?
            [0, 1, 2].map(index => <tr key={index} className="rc-list-table-placeholder" aria-hidden="true">
              <td colSpan={span}><span className="rc-skeleton"/></td>
            </tr>) :
            <tr className="rc-list-table-empty"><td colSpan={span}>{empty}</td></tr> :
            rows.map(row)}
        </tbody>
      </table>
    </div>
    {loading && rows.length === 0 && <p className="rc-visually-hidden" role="status">{labels.loading}</p>}
    {rows.length > 0 && tablenav("bottom")}
  </div>;
}
