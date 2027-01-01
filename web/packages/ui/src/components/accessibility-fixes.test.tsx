import { act, render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, it, vi } from "vitest";
import { Card, CardHeader, CardTitle } from "./card";
import { PageHeader } from "./page-header";
import { PageTitleSuffixProvider } from "./page-title";
import { Table, TableBody, TableCell, TableRow } from "./table";
import { ToastProvider, useToast } from "./toast";

afterEach(() => {
  document.title = "";
  vi.useRealTimers();
});

describe("Card", () => {
  it("renders its title as a level-2 heading under the page's h1", () => {
    render(
      <>
        <PageHeader title="Dashboard" />
        <Card>
          <CardHeader>
            <CardTitle>Resources</CardTitle>
          </CardHeader>
        </Card>
      </>,
    );
    expect(screen.getByRole("heading", { level: 2, name: "Resources" })).toBeTruthy();
    expect(screen.queryByRole("heading", { level: 3 })).toBeNull();
  });
});

describe("PageHeader document title", () => {
  it("sets the tab title to '<page> · minerva' by default", () => {
    render(<PageHeader title="Applications" />);
    expect(document.title).toBe("Applications · minerva");
  });

  it("uses the suffix supplied by the shell", () => {
    render(
      <PageTitleSuffixProvider suffix="shop · minerva">
        <PageHeader title="Builds" />
      </PageTitleSuffixProvider>,
    );
    expect(document.title).toBe("Builds · shop · minerva");
  });

  it("leaves the title alone when the heading is not plain text", () => {
    document.title = "before";
    render(<PageHeader title={<span>Rich</span>} />);
    expect(document.title).toBe("before");
  });
});

describe("Table scroll region", () => {
  it("can be focused from the keyboard so a horizontally scrolled table stays readable", async () => {
    const user = userEvent.setup();
    render(
      <Table aria-label="Audit events">
        <TableBody>
          <TableRow>
            <TableCell>row</TableCell>
          </TableRow>
        </TableBody>
      </Table>,
    );
    await user.tab();
    expect(document.activeElement).toBe(screen.getByRole("region", { name: "Audit events" }));
  });
});

describe("Toast", () => {
  // biome-ignore lint/correctness/noComponentHookFactories: test-local helper component
  function Trigger() {
    const { toast } = useToast();
    return (
      <>
        <button type="button" onClick={() => toast({ title: "Saved" })}>
          ok
        </button>
        <button type="button" onClick={() => toast({ title: "Failed", variant: "destructive" })}>
          fail
        </button>
      </>
    );
  }

  it("keeps an error toast until it is dismissed, while a normal one expires", async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    const user = userEvent.setup({ advanceTimers: vi.advanceTimersByTime });
    render(
      <ToastProvider closeLabel="Close">
        <Trigger />
      </ToastProvider>,
    );
    await user.click(screen.getByText("ok"));
    await user.click(screen.getByText("fail"));
    expect(await screen.findByText("Saved")).toBeTruthy();
    await act(async () => {
      vi.advanceTimersByTime(30_000);
    });
    expect(screen.queryByText("Saved")).toBeNull();
    expect(screen.getByText("Failed")).toBeTruthy();
  });
});
