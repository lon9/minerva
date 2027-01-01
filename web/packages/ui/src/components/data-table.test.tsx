import { render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it, vi } from "vitest";
import { axe } from "vitest-axe";
import { DataTable, type DataTableColumn, type DataTableLabels } from "./data-table";

interface Row {
  id: string;
  name: string;
  replicas: number;
}

const ROWS: Row[] = [
  { id: "1", name: "web", replicas: 3 },
  { id: "2", name: "api", replicas: 10 },
  { id: "3", name: "worker", replicas: 2 },
];

const COLUMNS: DataTableColumn<Row>[] = [
  { id: "name", header: "Name", cell: (r) => r.name, sortValue: (r) => r.name },
  { id: "replicas", header: "Replicas", cell: (r) => String(r.replicas), sortValue: (r) => r.replicas },
  { id: "actions", header: "Actions", cell: () => <button type="button">Open</button> },
];

const LABELS: DataTableLabels = {
  filter: "Filter rows",
  noResults: "No matching rows",
  previous: "Previous page",
  next: "Next page",
  pageOf: (page, total) => `Page ${page} of ${total}`,
};

function names() {
  return screen
    .getAllByRole("row")
    .slice(1)
    .map((r) => within(r).getAllByRole("cell")[0].textContent);
}

const base = {
  columns: COLUMNS,
  data: ROWS,
  getRowId: (r: Row) => r.id,
  labels: LABELS,
  filterText: (r: Row) => r.name,
};

describe("DataTable", () => {
  it("renders headers and rows and passes axe", async () => {
    const { container } = render(<DataTable {...base} />);
    expect(screen.getAllByRole("columnheader").map((h) => h.textContent)).toEqual(["Name", "Replicas", "Actions"]);
    expect(names()).toEqual(["web", "api", "worker"]);
    expect(await axe(container)).toHaveNoViolations();
  });

  it("names the scroll region after the table when ariaLabel is given", () => {
    render(<DataTable {...base} ariaLabel="Applications" />);
    expect(screen.getByRole("region", { name: "Applications" })).toBeTruthy();
  });

  it("cycles sort asc -> desc -> none and exposes aria-sort", async () => {
    const user = userEvent.setup();
    render(<DataTable {...base} />);
    const header = () => screen.getByRole("columnheader", { name: /Name/ });
    await user.click(within(header()).getByRole("button"));
    expect(names()).toEqual(["api", "web", "worker"]);
    expect(header().getAttribute("aria-sort")).toBe("ascending");
    await user.click(within(header()).getByRole("button"));
    expect(names()).toEqual(["worker", "web", "api"]);
    expect(header().getAttribute("aria-sort")).toBe("descending");
    await user.click(within(header()).getByRole("button"));
    expect(names()).toEqual(["web", "api", "worker"]);
    expect(header().getAttribute("aria-sort")).toBeNull();
  });

  it("sorts numbers numerically, not lexically", async () => {
    const user = userEvent.setup();
    render(<DataTable {...base} />);
    await user.click(within(screen.getByRole("columnheader", { name: /Replicas/ })).getByRole("button"));
    expect(names()).toEqual(["worker", "web", "api"]);
  });

  it("does not render a sort button for unsortable columns", () => {
    render(<DataTable {...base} />);
    expect(within(screen.getByRole("columnheader", { name: "Actions" })).queryByRole("button")).toBeNull();
  });

  it("filters by text case-insensitively and shows the no-results message", async () => {
    const user = userEvent.setup();
    render(<DataTable {...base} />);
    const input = screen.getByRole("searchbox", { name: "Filter rows" });
    await user.type(input, "WE");
    expect(names()).toEqual(["web"]);
    await user.clear(input);
    await user.type(input, "zzz");
    expect(screen.getByText("No matching rows")).toBeTruthy();
  });

  it("hides the filter box when filterText is not provided", () => {
    render(<DataTable {...base} filterText={undefined} />);
    expect(screen.queryByRole("searchbox")).toBeNull();
  });

  it("paginates and disables Next on the last page", async () => {
    const user = userEvent.setup();
    render(<DataTable {...base} pageSize={2} />);
    expect(names()).toEqual(["web", "api"]);
    expect(screen.getByText("Page 1 of 2")).toBeTruthy();
    await user.click(screen.getByRole("button", { name: "Next page" }));
    expect(names()).toEqual(["worker"]);
    expect((screen.getByRole("button", { name: "Next page" }) as HTMLButtonElement).disabled).toBe(true);
  });

  it("returns to page 1 when the filter changes", async () => {
    const user = userEvent.setup();
    render(<DataTable {...base} pageSize={1} />);
    await user.click(screen.getByRole("button", { name: "Next page" }));
    await user.click(screen.getByRole("button", { name: "Next page" }));
    expect(names()).toEqual(["worker"]);
    await user.type(screen.getByRole("searchbox"), "w");
    expect(names()).toEqual(["web"]);
  });

  it("hides the pager when everything fits on one page", () => {
    render(<DataTable {...base} pageSize={10} />);
    expect(screen.queryByRole("button", { name: "Next page" })).toBeNull();
  });

  it("supports controlled state for URL-backed lists", async () => {
    const user = userEvent.setup();
    const onQueryChange = vi.fn();
    const onSortChange = vi.fn();
    const onPageChange = vi.fn();
    render(
      <DataTable
        {...base}
        pageSize={2}
        query="web"
        onQueryChange={onQueryChange}
        sort={{ columnId: "name", direction: "desc" }}
        onSortChange={onSortChange}
        page={1}
        onPageChange={onPageChange}
      />,
    );
    expect(names()).toEqual(["web"]);
    expect((screen.getByRole("searchbox") as HTMLInputElement).value).toBe("web");
    await user.type(screen.getByRole("searchbox"), "x");
    expect(onQueryChange).toHaveBeenLastCalledWith("webx");
    await user.click(within(screen.getByRole("columnheader", { name: /Name/ })).getByRole("button"));
    expect(onSortChange).toHaveBeenCalledWith(null);
  });

  it("shows skeleton rows while loading", () => {
    render(<DataTable {...base} data={[]} loading />);
    expect(screen.getByRole("table").getAttribute("aria-busy")).toBe("true");
    expect(screen.queryByText("No matching rows")).toBeNull();
  });

  it("renders the empty state for an empty dataset", () => {
    render(<DataTable {...base} data={[]} emptyState={<p>No applications yet</p>} />);
    expect(screen.getByText("No applications yet")).toBeTruthy();
  });

  it("shows the matching count and narrows it when filtering", async () => {
    const user = userEvent.setup();
    const labels = { ...LABELS, count: (shown: number, total: number) => `${shown} of ${total} items` };
    render(<DataTable {...base} labels={labels} />);
    expect(screen.getByText("3 of 3 items")).toBeTruthy();
    await user.type(screen.getByRole("searchbox"), "w");
    expect(screen.getByText("2 of 3 items")).toBeTruthy();
  });

  it("shows the truncation note when the list is only the first page of the server", () => {
    render(<DataTable {...base} truncatedNote="Showing the first 3 only" />);
    expect(screen.getByText("Showing the first 3 only")).toBeTruthy();
  });

  const SIZE_FACET = {
    id: "size",
    label: "Size",
    allLabel: "All sizes",
    options: [
      { value: "big", label: "Big" },
      { value: "small", label: "Small" },
    ],
    value: (r: Row) => (r.replicas >= 3 ? "big" : "small"),
  };

  it("filters by a select facet and reports the change for URL-backed state", async () => {
    const user = userEvent.setup();
    const onFilterValuesChange = vi.fn();
    render(<DataTable {...base} facets={[SIZE_FACET]} onFilterValuesChange={onFilterValuesChange} />);
    await user.selectOptions(screen.getByRole("combobox", { name: "Size" }), "small");
    expect(names()).toEqual(["worker"]);
    expect(onFilterValuesChange).toHaveBeenLastCalledWith({ size: "small" });
  });

  it("honours controlled facet values", () => {
    render(
      <DataTable {...base} facets={[SIZE_FACET]} filterValues={{ size: "big" }} onFilterValuesChange={() => {}} />,
    );
    expect(names()).toEqual(["web", "api"]);
  });

  it("uses compact rows", () => {
    render(<DataTable {...base} />);
    expect(screen.getAllByRole("cell")[0].className).toContain("py-2");
  });

  it("makes rows navigable via onRowClick without breaking inner buttons", async () => {
    const user = userEvent.setup();
    const onRowClick = vi.fn();
    render(<DataTable {...base} onRowClick={onRowClick} />);
    await user.click(screen.getByText("api"));
    expect(onRowClick).toHaveBeenCalledWith(ROWS[1]);
    onRowClick.mockClear();
    await user.click(screen.getAllByRole("button", { name: "Open" })[0]);
    expect(onRowClick).not.toHaveBeenCalled();
  });
});
