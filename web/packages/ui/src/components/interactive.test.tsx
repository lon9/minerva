import { render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it, vi } from "vitest";
import { axe } from "vitest-axe";
import { ConfirmDialog } from "./confirm-dialog";
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuTrigger } from "./dropdown-menu";
import { FormField } from "./form-field";
import { Select } from "./select";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "./tabs";
import { ToastProvider, useToast } from "./toast";
import { Tooltip } from "./tooltip";

const OPTIONS = [
  { value: "dev", label: "Development" },
  { value: "prod", label: "Production" },
  { value: "old", label: "Legacy", disabled: true },
];

describe("Select", () => {
  it("shows the placeholder, opens with the keyboard and reports the choice", async () => {
    const user = userEvent.setup();
    const onValueChange = vi.fn();
    render(<Select aria-label="Environment" placeholder="Pick one" options={OPTIONS} onValueChange={onValueChange} />);
    const trigger = screen.getByRole("combobox", { name: "Environment" });
    expect(trigger.textContent).toContain("Pick one");
    trigger.focus();
    await user.keyboard("{Enter}");
    await user.click(await screen.findByRole("option", { name: "Production" }));
    expect(onValueChange).toHaveBeenCalledWith("prod");
  });

  it("renders the selected label and disables disabled options", async () => {
    const user = userEvent.setup();
    render(<Select aria-label="Environment" value="dev" options={OPTIONS} onValueChange={() => {}} />);
    const trigger = screen.getByRole("combobox");
    expect(trigger.textContent).toContain("Development");
    await user.click(trigger);
    expect((await screen.findByRole("option", { name: "Legacy" })).getAttribute("aria-disabled")).toBe("true");
  });

  it("takes its id and invalid state from FormField", () => {
    render(
      <FormField label="Environment" error="Required">
        {(props) => <Select {...props} options={OPTIONS} onValueChange={() => {}} />}
      </FormField>,
    );
    const trigger = screen.getByRole("combobox", { name: "Environment" });
    expect(trigger.getAttribute("aria-invalid")).toBe("true");
  });
});

describe("Tabs", () => {
  it("switches panels and passes axe", async () => {
    const user = userEvent.setup();
    const { container } = render(
      <Tabs defaultValue="a">
        <TabsList aria-label="Sections">
          <TabsTrigger value="a">Overview</TabsTrigger>
          <TabsTrigger value="b">Logs</TabsTrigger>
        </TabsList>
        <TabsContent value="a">first</TabsContent>
        <TabsContent value="b">second</TabsContent>
      </Tabs>,
    );
    expect(screen.getByText("first")).toBeTruthy();
    await user.click(screen.getByRole("tab", { name: "Logs" }));
    expect(screen.getByText("second")).toBeTruthy();
    expect(screen.getByRole("tab", { name: "Logs" }).getAttribute("aria-selected")).toBe("true");
    expect(await axe(container)).toHaveNoViolations();
  });
});

describe("Tooltip", () => {
  it("reveals its content on keyboard focus", async () => {
    const user = userEvent.setup();
    render(
      <Tooltip content="Copy to clipboard">
        <button type="button">Copy</button>
      </Tooltip>,
    );
    await user.tab();
    expect((await screen.findAllByText("Copy to clipboard")).length).toBeGreaterThan(0);
  });
});

describe("DropdownMenu", () => {
  it("opens from the trigger and runs the selected item", async () => {
    const user = userEvent.setup();
    const onSelect = vi.fn();
    render(
      <DropdownMenu>
        <DropdownMenuTrigger asChild>
          <button type="button">Actions</button>
        </DropdownMenuTrigger>
        <DropdownMenuContent>
          <DropdownMenuItem onSelect={onSelect}>Delete</DropdownMenuItem>
        </DropdownMenuContent>
      </DropdownMenu>,
    );
    await user.click(screen.getByRole("button", { name: "Actions" }));
    await user.click(await screen.findByRole("menuitem", { name: "Delete" }));
    expect(onSelect).toHaveBeenCalled();
  });
});

describe("Toast", () => {
  // biome-ignore lint/correctness/noComponentHookFactories: test-local helper component
  function Trigger({ variant }: { variant?: "default" | "destructive" }) {
    const { toast } = useToast();
    return (
      <button type="button" onClick={() => toast({ title: "Saved", description: "All good", variant })}>
        fire
      </button>
    );
  }

  it("shows a toast with title and description", async () => {
    const user = userEvent.setup();
    render(
      <ToastProvider closeLabel="Close">
        <Trigger />
      </ToastProvider>,
    );
    await user.click(screen.getByText("fire"));
    expect(await screen.findByText("Saved")).toBeTruthy();
    expect(screen.getByText("All good")).toBeTruthy();
  });

  it("can be dismissed", async () => {
    const user = userEvent.setup();
    render(
      <ToastProvider closeLabel="Close">
        <Trigger />
      </ToastProvider>,
    );
    await user.click(screen.getByText("fire"));
    await user.click(await screen.findByRole("button", { name: "Close" }));
    await waitFor(() => expect(screen.queryByText("Saved")).toBeNull());
  });

  it("throws outside the provider", () => {
    const spy = vi.spyOn(console, "error").mockImplementation(() => {});
    expect(() => render(<Trigger />)).toThrow(/ToastProvider/);
    spy.mockRestore();
  });
});

describe("ConfirmDialog", () => {
  const base = {
    open: true,
    onOpenChange: () => {},
    title: "Delete application",
    description: "This cannot be undone.",
    confirmLabel: "Delete",
    cancelLabel: "Cancel",
  };

  it("confirms immediately when no name is required", async () => {
    const user = userEvent.setup();
    const onConfirm = vi.fn();
    render(<ConfirmDialog {...base} onConfirm={onConfirm} />);
    await user.click(screen.getByRole("button", { name: "Delete" }));
    expect(onConfirm).toHaveBeenCalledTimes(1);
  });

  it("keeps confirm disabled until the exact name is typed", async () => {
    const user = userEvent.setup();
    const onConfirm = vi.fn();
    render(
      <ConfirmDialog
        {...base}
        confirmText="my-app"
        typeToConfirmLabel="Type my-app to confirm"
        onConfirm={onConfirm}
      />,
    );
    const dialog = screen.getByRole("alertdialog");
    const confirm = within(dialog).getByRole("button", { name: "Delete" }) as HTMLButtonElement;
    expect(confirm.disabled).toBe(true);
    const input = within(dialog).getByLabelText("Type my-app to confirm");
    await user.type(input, "my-ap");
    expect(confirm.disabled).toBe(true);
    await user.type(input, "p");
    expect(confirm.disabled).toBe(false);
    await user.click(confirm);
    expect(onConfirm).toHaveBeenCalledTimes(1);
  });

  it("cancels without confirming", async () => {
    const user = userEvent.setup();
    const onOpenChange = vi.fn();
    const onConfirm = vi.fn();
    render(<ConfirmDialog {...base} onOpenChange={onOpenChange} onConfirm={onConfirm} />);
    await user.click(screen.getByRole("button", { name: "Cancel" }));
    expect(onOpenChange).toHaveBeenCalledWith(false);
    expect(onConfirm).not.toHaveBeenCalled();
  });

  it("disables both buttons and shows the pending label while confirming", () => {
    render(<ConfirmDialog {...base} pending pendingLabel="Deleting..." onConfirm={() => {}} />);
    expect((screen.getByRole("button", { name: "Deleting..." }) as HTMLButtonElement).disabled).toBe(true);
    expect((screen.getByRole("button", { name: "Cancel" }) as HTMLButtonElement).disabled).toBe(true);
  });

  it("clears the typed name when reopened", async () => {
    const user = userEvent.setup();
    const { rerender } = render(
      <ConfirmDialog {...base} confirmText="x" typeToConfirmLabel="Type x" onConfirm={() => {}} />,
    );
    await user.type(screen.getByLabelText("Type x"), "x");
    rerender(<ConfirmDialog {...base} open={false} confirmText="x" typeToConfirmLabel="Type x" onConfirm={() => {}} />);
    rerender(<ConfirmDialog {...base} confirmText="x" typeToConfirmLabel="Type x" onConfirm={() => {}} />);
    expect((screen.getByLabelText("Type x") as HTMLInputElement).value).toBe("");
  });
});
