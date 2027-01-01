import { Code, ConnectError } from "@connectrpc/connect";
import { FunctionAuth, ResourcePhase } from "@minerva/api-client";
import { act, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it, vi } from "vitest";
import { publishNotification } from "../../lib/live-refetch";
import {
  createMockApiClients,
  ENV_ID,
  FN_ID,
  FN_PARAM,
  FUNCTIONS_ROUTE,
  fn,
  fnWithSettings,
  PROJECT_ID,
  renderFunctions,
} from "./test-fixtures";

const OTHER_ID = "77777777-7777-4777-8777-777777777777";

function renderList(apiClients = createMockApiClients()) {
  return renderFunctions(apiClients);
}

describe("FunctionList", () => {
  it("shows when each function was created", async () => {
    renderList(
      createMockApiClients({
        functionAdmin: {
          listFunctions: vi
            .fn()
            .mockResolvedValue({ functions: [fn({ createTime: { seconds: 1_700_000_000n, nanos: 0 } })] }),
        },
      }),
    );

    await screen.findByText("Hello");
    const table = within(screen.getByRole("table"));
    expect(table.getByRole("columnheader", { name: /Created/ })).toBeTruthy();
    expect(table.getByText((_, el) => el?.tagName === "TIME")).toBeTruthy();
  });

  it("lists the Environment's functions with endpoint, invocation auth and status", async () => {
    const apiClients = renderList(
      createMockApiClients({
        functionAdmin: {
          listFunctions: vi.fn().mockResolvedValue({
            functions: [
              fn(),
              fnWithSettings(
                { displayName: "Open", invocationAuth: FunctionAuth.PUBLIC },
                { functionId: OTHER_ID, name: "open", hostname: "open.apps.example.com", activeVersionRef: "" },
              ),
            ],
          }),
        },
      }),
    );

    expect(await screen.findByText("Hello")).toBeTruthy();
    expect(screen.getByRole("link", { name: "https://hello.apps.example.com" }).getAttribute("href")).toBe(
      "https://hello.apps.example.com",
    );
    expect(screen.getByRole("link", { name: "https://open.apps.example.com" })).toBeTruthy();
    expect(screen.getByText("IAM")).toBeTruthy();
    expect(screen.getByText("Public")).toBeTruthy();
    const table = within(screen.getByRole("table"));
    expect(table.getByText("Ready")).toBeTruthy();
    expect(table.getByText("No active version")).toBeTruthy();
    expect(apiClients.functionAdmin.listFunctions).toHaveBeenCalledWith({
      projectId: PROJECT_ID,
      environmentId: ENV_ID,
    });
  });

  it("puts the Status column right after Name so it stays visible when the table scrolls sideways", async () => {
    renderList();

    await screen.findByText("Hello");
    const headers = within(screen.getByRole("table")).getAllByRole("columnheader");
    expect(headers[0]?.textContent).toContain("Name");
    expect(headers[1]?.textContent).toBe("Status");
  });

  it("links each function to its detail page, named for readability", async () => {
    renderList();

    const link = await screen.findByRole("link", { name: "Hello" });

    expect(link.getAttribute("href")).toBe(`${FUNCTIONS_ROUTE}/${FN_PARAM}`);
  });

  it("shows a function that is not ready as not ready", async () => {
    renderList(
      createMockApiClients({
        functionAdmin: {
          listFunctions: vi.fn().mockResolvedValue({
            functions: [
              fn({
                conditions: [
                  { type: "Ready", status: "False" },
                  { type: "Degraded", status: "True", reason: "BuildMissing" },
                ],
              }),
            ],
          }),
        },
      }),
    );

    await screen.findByText("Hello");
    expect(within(screen.getByRole("table")).getByText("Not ready")).toBeTruthy();
  });

  it("narrows the list with the status filter", async () => {
    const user = userEvent.setup();
    renderList(
      createMockApiClients({
        functionAdmin: {
          listFunctions: vi.fn().mockResolvedValue({
            functions: [
              fn(),
              fnWithSettings(
                { displayName: "Open" },
                { functionId: OTHER_ID, name: "open", hostname: "open.apps.example.com", activeVersionRef: "" },
              ),
            ],
          }),
        },
      }),
    );

    expect(await screen.findByText("2 of 2")).toBeTruthy();
    await user.selectOptions(screen.getByRole("combobox", { name: "Status" }), "noVersion");

    expect(screen.getByText("Open")).toBeTruthy();
    expect(screen.queryByText("Hello")).toBeNull();
    expect(screen.getByText("1 of 2")).toBeTruthy();
  });

  it("shows a function whose pod cannot start as Not ready, not Preparing", async () => {
    renderList(
      createMockApiClients({
        functionAdmin: {
          listFunctions: vi.fn().mockResolvedValue({
            functions: [
              { ...fn(), status: { phase: ResourcePhase.IN_PROGRESS, reason: "CrashLoop", message: "exited" } },
            ],
          }),
        },
      }),
    );

    await screen.findByText("Hello");
    const row = screen.getByText("Hello").closest("tr") as HTMLElement;
    expect(within(row).getByText("Not ready")).toBeTruthy();
  });

  it("shows an empty state when there are no functions", async () => {
    renderList(
      createMockApiClients({ functionAdmin: { listFunctions: vi.fn().mockResolvedValue({ functions: [] }) } }),
    );

    expect(await screen.findByText("No functions yet")).toBeTruthy();
    // The header's button and the one in the empty state.
    expect(screen.getAllByRole("button", { name: "Create function" })).toHaveLength(2);
  });

  it("offers a retry when the list fails to load", async () => {
    const listFunctions = vi
      .fn()
      .mockRejectedValueOnce(new Error("boom"))
      .mockResolvedValue({ functions: [fn()] });
    const user = userEvent.setup();
    renderList(createMockApiClients({ functionAdmin: { listFunctions } }));

    await user.click(await screen.findByRole("button", { name: "Retry" }));

    expect(await screen.findByText("Hello")).toBeTruthy();
  });

  it("filters the table by the ?q= query param", async () => {
    const listFunctions = vi.fn().mockResolvedValue({
      functions: [fn(), fnWithSettings({ displayName: "Worker" }, { functionId: OTHER_ID, name: "worker" })],
    });
    const user = userEvent.setup();
    renderList(createMockApiClients({ functionAdmin: { listFunctions } }));

    await user.type(await screen.findByRole("searchbox", { name: "Filter functions" }), "work");

    expect(screen.queryByText("Hello")).toBeNull();
    expect(screen.getByText("Worker")).toBeTruthy();
    expect(screen.getByTestId("location").textContent).toContain("q=work");
  });

  describe("create", () => {
    async function openDialog(user: ReturnType<typeof userEvent.setup>) {
      await user.click(await screen.findByRole("button", { name: "Create function" }));
      return screen.findByRole("dialog");
    }

    async function fill(user: ReturnType<typeof userEvent.setup>) {
      const dialog = await openDialog(user);
      await user.type(within(dialog).getByLabelText("Function name"), "Hello");
      await user.type(within(dialog).getByLabelText(/^Name/), "hello");
      return dialog;
    }

    it("creates a function with the entered display name and name, then opens it", async () => {
      const user = userEvent.setup();
      const apiClients = renderList();
      await screen.findByText("Hello");

      const dialog = await fill(user);
      await user.click(within(dialog).getByRole("button", { name: "Create" }));

      await waitFor(() =>
        expect(apiClients.functionAdmin.createFunction).toHaveBeenCalledWith({
          projectId: PROJECT_ID,
          environmentId: ENV_ID,
          name: "hello",
          settings: { displayName: "Hello" },
        }),
      );
      expect(await screen.findByRole("heading", { name: "Hello", level: 1 })).toBeTruthy();
      expect(screen.getByTestId("location").textContent).toBe(`${FUNCTIONS_ROUTE}/${FN_PARAM}`);
    });

    it("retries create while the environment namespace is not ready", async () => {
      const createFunction = vi
        .fn()
        .mockRejectedValueOnce(new ConnectError("namespace not ready", Code.Unavailable))
        .mockResolvedValue(fn());
      const user = userEvent.setup();
      const apiClients = renderList(createMockApiClients({ functionAdmin: { createFunction } }));
      await screen.findByText("Hello");

      const dialog = await fill(user);
      await user.click(within(dialog).getByRole("button", { name: "Create" }));

      await waitFor(() => expect(apiClients.functionAdmin.createFunction).toHaveBeenCalledTimes(2));
    });

    it("disables Create while the display name or name is empty", async () => {
      const user = userEvent.setup();
      renderList();
      await screen.findByText("Hello");

      const dialog = await openDialog(user);
      const create = within(dialog).getByRole("button", { name: "Create" }) as HTMLButtonElement;
      expect(create.disabled).toBe(true);
      await user.type(within(dialog).getByLabelText("Function name"), "Hello");
      expect(create.disabled).toBe(true);
      await user.type(within(dialog).getByLabelText(/^Name/), "hello");
      expect(create.disabled).toBe(false);
    });

    it("shows the server's error inside the dialog when create fails", async () => {
      const createFunction = vi.fn().mockRejectedValue(new Error("name already exists"));
      const user = userEvent.setup();
      renderList(createMockApiClients({ functionAdmin: { createFunction } }));
      await screen.findByText("Hello");

      const dialog = await fill(user);
      await user.click(within(dialog).getByRole("button", { name: "Create" }));

      expect(await within(dialog).findByText(/name already exists/)).toBeTruthy();
    });
  });

  describe("live refresh (ADR-0102)", () => {
    it("refetches when a notification names a function", async () => {
      const apiClients = renderList();
      await screen.findByText("Hello");

      act(() => publishNotification({ function_id: FN_ID }));

      await waitFor(() => expect(apiClients.functionAdmin.listFunctions).toHaveBeenCalledTimes(2));
    });
  });
});
