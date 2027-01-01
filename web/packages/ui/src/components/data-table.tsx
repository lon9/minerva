import { ArrowDown, ArrowUp, ArrowUpDown } from "lucide-react";
import * as React from "react";
import { cn } from "../utils/cn";
import { Button } from "./button";
import { Input } from "./input";
import { Skeleton } from "./skeleton";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "./table";

export type SortDirection = "asc" | "desc";
export interface SortState {
  columnId: string;
  direction: SortDirection;
}

export interface DataTableColumn<T> {
  id: string;
  header: React.ReactNode;
  cell: (row: T) => React.ReactNode;
  /** Makes the column sortable. Numbers compare numerically, strings with a numeric-aware collator. */
  sortValue?: (row: T) => string | number;
  className?: string;
}

export interface DataTableLabels {
  filter: string;
  noResults: string;
  previous: string;
  next: string;
  pageOf: (page: number, totalPages: number) => string;
  /** Renders "N of M" above the table. Omit to hide the count. */
  count?: (shown: number, total: number) => string;
}

/** A select-style filter on a column value. Its value lives in the URL when `filterValues` is controlled. */
export interface DataTableFacet<T> {
  id: string;
  label: string;
  /** Text of the "no filter" option. */
  allLabel: string;
  options: readonly { value: string; label: string }[];
  value: (row: T) => string;
}

export interface DataTableProps<T> {
  columns: readonly DataTableColumn<T>[];
  data: readonly T[];
  getRowId: (row: T) => string;
  labels: DataTableLabels;
  /** Text a row is matched against by the filter box. Omit to hide the filter. */
  filterText?: (row: T) => string;
  pageSize?: number;
  loading?: boolean;
  /** Shown instead of the table when `data` is empty (and not loading). */
  emptyState?: React.ReactNode;
  onRowClick?: (row: T) => void;
  /** Controlled state, for lists whose filter/sort/page live in the URL. Each pair is independent. */
  query?: string;
  onQueryChange?: (query: string) => void;
  sort?: SortState | null;
  onSortChange?: (sort: SortState | null) => void;
  page?: number;
  onPageChange?: (page: number) => void;
  /** Select filters shown beside the text filter. */
  facets?: readonly DataTableFacet<T>[];
  /** Controlled facet values keyed by facet id. An absent key means "all". */
  filterValues?: Readonly<Record<string, string>>;
  onFilterValuesChange?: (values: Record<string, string>) => void;
  /** Shown when the list is only the first part of what the server has (server-side paging). */
  truncatedNote?: string;
  /** Names the table's scroll region for assistive technology (usually the list's title). */
  ariaLabel?: string;
}

const DEFAULT_PAGE_SIZE = 20;
const SKELETON_ROWS = 5;
const collator = new Intl.Collator(undefined, { numeric: true, sensitivity: "base" });

function compare(a: string | number, b: string | number): number {
  if (typeof a === "number" && typeof b === "number") return a - b;
  return collator.compare(String(a), String(b));
}

function useControllable<V>(controlled: V | undefined, onChange: ((v: V) => void) | undefined, initial: V) {
  const [internal, setInternal] = React.useState<V>(initial);
  const isControlled = controlled !== undefined;
  const set = (next: V) => {
    if (!isControlled) setInternal(next);
    onChange?.(next);
  };
  return [isControlled ? controlled : internal, set] as const;
}

function nextSort(current: SortState | null, columnId: string): SortState | null {
  if (current?.columnId !== columnId) return { columnId, direction: "asc" };
  return current.direction === "asc" ? { columnId, direction: "desc" } : null;
}

const INTERACTIVE = "a,button,input,select,textarea,[role=button],[role=menuitem]";

function DataTable<T>({
  columns,
  data,
  getRowId,
  labels,
  filterText,
  pageSize = DEFAULT_PAGE_SIZE,
  loading = false,
  emptyState,
  onRowClick,
  query: queryProp,
  onQueryChange,
  sort: sortProp,
  onSortChange,
  page: pageProp,
  onPageChange,
  facets,
  filterValues: filterValuesProp,
  onFilterValuesChange,
  truncatedNote,
  ariaLabel,
}: DataTableProps<T>) {
  const [query, setQuery] = useControllable(queryProp, onQueryChange, "");
  const [sort, setSort] = useControllable<SortState | null>(sortProp, onSortChange, null);
  const [rawPage, setPage] = useControllable(pageProp, onPageChange, 1);
  const [facetValues, setFacetValues] = useControllable<Readonly<Record<string, string>>>(
    filterValuesProp,
    onFilterValuesChange,
    {},
  );

  const rows = React.useMemo(() => {
    const needle = query.trim().toLowerCase();
    const byText = filterText && needle ? data.filter((row) => filterText(row).toLowerCase().includes(needle)) : data;
    const filtered = (facets ?? []).reduce((acc, facet) => {
      const wanted = facetValues[facet.id];
      return wanted ? acc.filter((row) => facet.value(row) === wanted) : acc;
    }, byText);
    const column = sort ? columns.find((c) => c.id === sort.columnId) : undefined;
    if (!sort || !column?.sortValue) return filtered;
    const sign = sort.direction === "asc" ? 1 : -1;
    const value = column.sortValue;
    return [...filtered].sort((a, b) => sign * compare(value(a), value(b)));
  }, [data, columns, filterText, query, sort, facets, facetValues]);

  const totalPages = Math.max(1, Math.ceil(rows.length / pageSize));
  const page = Math.min(Math.max(1, rawPage), totalPages);
  const visible = rows.slice((page - 1) * pageSize, page * pageSize);

  if (!loading && data.length === 0 && emptyState) return <>{emptyState}</>;

  return (
    <div className="flex flex-col gap-3">
      {filterText || facets?.length ? (
        <div className="flex flex-wrap items-center gap-2">
          {filterText ? (
            <Input
              type="search"
              role="searchbox"
              aria-label={labels.filter}
              placeholder={labels.filter}
              className="max-w-xs"
              value={query}
              onChange={(e) => {
                setQuery(e.target.value);
                setPage(1);
              }}
            />
          ) : null}
          {facets?.map((facet) => (
            <select
              key={facet.id}
              aria-label={facet.label}
              className="h-9 rounded-md border border-input bg-background px-2 text-sm"
              value={facetValues[facet.id] ?? ""}
              onChange={(e) => {
                const { [facet.id]: _dropped, ...rest } = facetValues;
                setFacetValues(e.target.value ? { ...rest, [facet.id]: e.target.value } : rest);
                setPage(1);
              }}
            >
              <option value="">{facet.allLabel}</option>
              {facet.options.map((o) => (
                <option key={o.value} value={o.value}>
                  {o.label}
                </option>
              ))}
            </select>
          ))}
        </div>
      ) : null}
      {!loading && (labels.count || truncatedNote) ? (
        <p className="text-sm text-muted-foreground" aria-live="polite">
          {labels.count ? labels.count(rows.length, data.length) : null}
          {labels.count && truncatedNote ? " · " : null}
          {truncatedNote}
        </p>
      ) : null}
      <div className="rounded-lg border border-border">
        <Table aria-busy={loading || undefined} aria-label={ariaLabel}>
          <TableHeader>
            <TableRow className="hover:bg-transparent">
              {columns.map((column) => {
                const active = sort?.columnId === column.id ? sort.direction : null;
                return (
                  <TableHead
                    key={column.id}
                    className={column.className}
                    aria-sort={active ? (active === "asc" ? "ascending" : "descending") : undefined}
                  >
                    {column.sortValue ? (
                      <button
                        type="button"
                        className="-ml-2 inline-flex items-center gap-1 rounded-sm px-2 py-1 hover:text-foreground"
                        onClick={() => setSort(nextSort(sort, column.id))}
                      >
                        {column.header}
                        {active === "asc" ? (
                          <ArrowUp className="size-3.5" aria-hidden="true" />
                        ) : active === "desc" ? (
                          <ArrowDown className="size-3.5" aria-hidden="true" />
                        ) : (
                          <ArrowUpDown className="size-3.5 opacity-50" aria-hidden="true" />
                        )}
                      </button>
                    ) : (
                      column.header
                    )}
                  </TableHead>
                );
              })}
            </TableRow>
          </TableHeader>
          <TableBody>
            {loading ? (
              Array.from({ length: SKELETON_ROWS }, (_, i) => (
                // biome-ignore lint/suspicious/noArrayIndexKey: static skeleton rows
                <TableRow key={i} className="hover:bg-transparent">
                  {columns.map((column) => (
                    <TableCell key={column.id} className="py-2">
                      <Skeleton className="h-4 w-3/4" />
                    </TableCell>
                  ))}
                </TableRow>
              ))
            ) : visible.length === 0 ? (
              <TableRow className="hover:bg-transparent">
                <TableCell colSpan={columns.length} className="py-10 text-center text-muted-foreground">
                  {labels.noResults}
                </TableCell>
              </TableRow>
            ) : (
              visible.map((row) => (
                <TableRow
                  key={getRowId(row)}
                  className={cn(onRowClick && "cursor-pointer")}
                  onClick={
                    onRowClick
                      ? (e) => {
                          if ((e.target as HTMLElement).closest(INTERACTIVE)) return;
                          onRowClick(row);
                        }
                      : undefined
                  }
                >
                  {columns.map((column) => (
                    <TableCell key={column.id} className={cn("py-2", column.className)}>
                      {column.cell(row)}
                    </TableCell>
                  ))}
                </TableRow>
              ))
            )}
          </TableBody>
        </Table>
      </div>
      {!loading && totalPages > 1 ? (
        <div className="flex items-center justify-end gap-3 text-sm text-muted-foreground">
          <span aria-live="polite">{labels.pageOf(page, totalPages)}</span>
          <Button variant="outline" size="sm" disabled={page <= 1} onClick={() => setPage(page - 1)}>
            {labels.previous}
          </Button>
          <Button variant="outline" size="sm" disabled={page >= totalPages} onClick={() => setPage(page + 1)}>
            {labels.next}
          </Button>
        </div>
      ) : null}
    </div>
  );
}

export { DataTable };
