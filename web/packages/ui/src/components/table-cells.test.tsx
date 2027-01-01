import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it, vi } from "vitest";
import { axe } from "vitest-axe";
import { DropdownMenuItem } from "./dropdown-menu";
import { FormDialog } from "./form-dialog";
import { FormField } from "./form-field";
import { IdCell } from "./id-cell";
import { Input } from "./input";
import { RowActions } from "./row-actions";
import { TableLink } from "./table-link";
import { TimeCell } from "./time-cell";

describe("IdCell", () => {
  const id = "7c9e6679-7425-40de-944b-e07fc1f90ae7";

  it("shows the first 8 characters and keeps the full id in the tooltip", () => {
    render(<IdCell id={id} />);
    const code = screen.getByText("7c9e6679");
    expect(code.getAttribute("title")).toBe(id);
  });

  it("copies the full id", async () => {
    const user = userEvent.setup();
    const writeText = vi.spyOn(navigator.clipboard, "writeText").mockResolvedValue();
    render(<IdCell id={id} copyLabel="Copy ID" />);
    await user.click(screen.getByRole("button", { name: "Copy ID" }));
    expect(writeText).toHaveBeenCalledWith(id);
  });

  it("does not truncate ids shorter than the limit", () => {
    render(<IdCell id="abc" />);
    expect(screen.getByText("abc")).toBeTruthy();
  });
});

describe("TimeCell", () => {
  it("renders the relative text with the absolute time on hover", () => {
    render(<TimeCell value="2026-11-18T09:00:00Z" relative="3 minutes ago" absolute="Nov 18, 2026" />);
    const el = screen.getByText("3 minutes ago");
    expect(el.tagName).toBe("TIME");
    expect(el.getAttribute("title")).toBe("Nov 18, 2026");
    expect(el.getAttribute("datetime")).toBe("2026-11-18T09:00:00Z");
  });
});

describe("TableLink", () => {
  it("renders an anchor, or the child element with asChild", () => {
    render(
      <>
        <TableLink href="/a">plain</TableLink>
        <TableLink asChild>
          <a href="/b">wrapped</a>
        </TableLink>
      </>,
    );
    expect(screen.getByRole("link", { name: "plain" }).getAttribute("href")).toBe("/a");
    const wrapped = screen.getByRole("link", { name: "wrapped" });
    expect(wrapped.getAttribute("href")).toBe("/b");
    expect(wrapped.className).toContain("underline-offset-4");
  });
});

describe("RowActions", () => {
  it("opens a menu from an icon-only trigger with an accessible name", async () => {
    const user = userEvent.setup();
    const onDelete = vi.fn();
    render(
      <RowActions label="Actions for web">
        <DropdownMenuItem destructive onSelect={onDelete}>
          Delete
        </DropdownMenuItem>
      </RowActions>,
    );
    await user.click(screen.getByRole("button", { name: "Actions for web" }));
    await user.click(screen.getByRole("menuitem", { name: "Delete" }));
    expect(onDelete).toHaveBeenCalled();
  });
});

describe("FormDialog", () => {
  const renderDialog = (props: Partial<React.ComponentProps<typeof FormDialog>> = {}) =>
    render(
      <FormDialog
        open
        onOpenChange={() => {}}
        title="Create application"
        description="Name it."
        onSubmit={() => {}}
        submitLabel="Create"
        cancelLabel="Cancel"
        closeLabel="Close"
        {...props}
      >
        <FormField label="Name" required>
          {(p) => <Input {...p} />}
        </FormField>
      </FormDialog>,
    );

  it("submits through the footer button and closes through Cancel and the X", async () => {
    const user = userEvent.setup();
    const onSubmit = vi.fn();
    const onOpenChange = vi.fn();
    renderDialog({ onSubmit, onOpenChange });
    await user.type(screen.getByLabelText(/Name/), "web");
    await user.click(screen.getByRole("button", { name: "Create" }));
    expect(onSubmit).toHaveBeenCalledTimes(1);
    await user.click(screen.getByRole("button", { name: "Cancel" }));
    await user.click(screen.getByRole("button", { name: "Close" }));
    expect(onOpenChange).toHaveBeenCalledWith(false);
  });

  it("shows the form-wide error as an alert and disables submit while pending", () => {
    renderDialog({ error: "Name already exists.", pending: true });
    expect(screen.getByRole("alert").textContent).toBe("Name already exists.");
    expect((screen.getByRole("button", { name: "Create" }) as HTMLButtonElement).disabled).toBe(true);
  });

  it("has no axe violations", async () => {
    renderDialog({ error: "Name already exists." });
    expect(await axe(document.body, { rules: { "color-contrast": { enabled: false } } })).toHaveNoViolations();
  });
});
