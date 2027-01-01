import { fireEvent, render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import * as React from "react";
import { describe, expect, it, vi } from "vitest";
import { type CommandItem, CommandPalette, useCommandPaletteShortcut } from "./command-palette";

const ITEMS: CommandItem[] = [
  { id: "apps", label: "Applications", group: "Compute", onSelect: vi.fn() },
  { id: "fns", label: "Functions", group: "Compute", keywords: ["lambda"], onSelect: vi.fn() },
  { id: "buckets", label: "Buckets", group: "Data", onSelect: vi.fn() },
];

function Harness({ items = ITEMS }: { items?: CommandItem[] }) {
  const [open, setOpen] = React.useState(false);
  useCommandPaletteShortcut(setOpen);
  return (
    <CommandPalette
      open={open}
      onOpenChange={setOpen}
      items={items}
      title="Command palette"
      placeholder="Search..."
      emptyLabel="No results"
    />
  );
}

describe("CommandPalette", () => {
  it("opens with Ctrl+K and again toggles closed", () => {
    render(<Harness />);
    expect(screen.queryByRole("dialog")).toBeNull();
    fireEvent.keyDown(document, { key: "k", ctrlKey: true });
    expect(screen.getByRole("dialog")).toBeTruthy();
    fireEvent.keyDown(document, { key: "k", ctrlKey: true });
    expect(screen.queryByRole("dialog")).toBeNull();
  });

  it("opens with Cmd+K", () => {
    render(<Harness />);
    fireEvent.keyDown(document, { key: "k", metaKey: true });
    expect(screen.getByRole("dialog")).toBeTruthy();
  });

  it("lists grouped items and filters by label and keywords", async () => {
    const user = userEvent.setup();
    render(<Harness />);
    fireEvent.keyDown(document, { key: "k", ctrlKey: true });
    expect(screen.getAllByRole("option")).toHaveLength(3);
    expect(screen.getByText("Compute")).toBeTruthy();
    await user.type(screen.getByPlaceholderText("Search..."), "lambda");
    expect(screen.getAllByRole("option").map((o) => o.textContent)).toEqual(["Functions"]);
  });

  it("shows the empty label when nothing matches", async () => {
    const user = userEvent.setup();
    render(<Harness />);
    fireEvent.keyDown(document, { key: "k", ctrlKey: true });
    await user.type(screen.getByPlaceholderText("Search..."), "zzzz");
    expect(screen.getByText("No results")).toBeTruthy();
  });

  it("runs the selected item and closes", async () => {
    const user = userEvent.setup();
    const onSelect = vi.fn();
    render(<Harness items={[{ id: "x", label: "Go home", onSelect }]} />);
    fireEvent.keyDown(document, { key: "k", ctrlKey: true });
    await user.click(screen.getByRole("option", { name: "Go home" }));
    expect(onSelect).toHaveBeenCalledTimes(1);
    expect(screen.queryByRole("dialog")).toBeNull();
  });

  it("selects the highlighted item with Enter", async () => {
    const user = userEvent.setup();
    const onSelect = vi.fn();
    render(<Harness items={[{ id: "x", label: "Go home", onSelect }]} />);
    fireEvent.keyDown(document, { key: "k", ctrlKey: true });
    await user.type(screen.getByPlaceholderText("Search..."), "go{Enter}");
    expect(onSelect).toHaveBeenCalledTimes(1);
  });

  it("does not hijack plain K or other modifier-less keys", () => {
    render(<Harness />);
    fireEvent.keyDown(document, { key: "k" });
    expect(screen.queryByRole("dialog")).toBeNull();
  });
});
