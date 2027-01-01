import type { ApiClients } from "@minerva/api-client";
import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { CurrentProjectProvider } from "../../lib/current-project-context";
import { renderFeature } from "../../test/render-feature";
import { ConfigList } from "./config-list";

const ENVIRONMENTS = [{ environmentId: "env-1", projectId: "project-1", name: "production" }];

const revision = (overrides: Record<string, unknown> = {}) => ({
  name: "app-2",
  projectId: "project-1",
  environmentId: "env-1",
  configName: "app",
  revision: 2,
  data: { LOG_LEVEL: "debug" },
  secretRefs: [{ name: "TOKEN", secret: "api-token", version: 2 }],
  databaseRefs: [{ name: "DATABASE_URL", databaseId: "db-1", key: "uri" }],
  kvRefs: [{ name: "CACHE_URL", kvStoreId: "kv-1", key: "uri" }],
  ...overrides,
});

function createMockApiClients(overrides: Record<string, unknown> = {}): ApiClients {
  return {
    projectAdmin: { listEnvironments: vi.fn().mockResolvedValue({ environments: ENVIRONMENTS }) },
    configAdmin: {
      listConfigRevisions: vi.fn().mockResolvedValue({ configRevisions: [revision()] }),
      createConfigRevision: vi.fn().mockResolvedValue(revision({ name: "app-3", revision: 3 })),
      deleteConfigRevision: vi.fn().mockResolvedValue({}),
      ...overrides,
    },
  } as unknown as ApiClients;
}

function renderList(clients: ApiClients, route = "/") {
  return renderFeature(
    <CurrentProjectProvider projectId="project-1" environmentId="env-1">
      <ConfigList apiClients={clients} />
    </CurrentProjectProvider>,
    { route },
  );
}

async function openCreateDialog(user: ReturnType<typeof userEvent.setup>) {
  await user.click(await screen.findByRole("button", { name: "Create revision" }));
  return screen.findByRole("dialog");
}

async function chooseRowAction(user: ReturnType<typeof userEvent.setup>, item: string): Promise<void> {
  await user.click((await screen.findAllByRole("button", { name: /^Actions for / }))[0]);
  await user.click(await screen.findByRole("menuitem", { name: item }));
}

describe("ConfigList", () => {
  beforeEach(() => {
    window.localStorage.clear();
  });

  it("lists revisions with non-secret values and their references", async () => {
    renderList(createMockApiClients());

    const row = (await screen.findByText("app-2")).closest("tr") as HTMLElement;
    expect(within(row).getByText(/LOG_LEVEL=debug/)).toBeTruthy();
    expect(within(row).getByText(/TOKEN.*api-token:2/)).toBeTruthy();
    expect(within(row).getByText(/DATABASE_URL.*db-1.*uri/)).toBeTruthy();
    expect(within(row).getByText(/CACHE_URL.*kv-1.*uri/)).toBeTruthy();
  });

  it("creates the next revision from values and references", async () => {
    const clients = createMockApiClients();
    const user = userEvent.setup();
    renderList(clients);
    await screen.findByText("app-2");

    const dialog = await openCreateDialog(user);
    await user.type(within(dialog).getByLabelText("Config name"), "app");
    await user.type(within(dialog).getByLabelText("Values"), "LOG_LEVEL=info{Enter}URL=http://x?a=b");
    await user.type(within(dialog).getByLabelText("Secret references"), "PASSWORD=db-password:3");
    await user.type(within(dialog).getByLabelText("Database references"), "DATABASE_URL=db-1:uri");
    await user.type(within(dialog).getByLabelText("KV references"), "CACHE_URL=kv-1:uri");
    await user.click(within(dialog).getByRole("button", { name: "Create revision" }));

    await waitFor(() =>
      expect(clients.configAdmin.createConfigRevision).toHaveBeenCalledWith({
        projectId: "project-1",
        environmentId: "env-1",
        configName: "app",
        data: { LOG_LEVEL: "info", URL: "http://x?a=b" },
        secretRefs: [{ name: "PASSWORD", secret: "db-password", version: 3 }],
        databaseRefs: [{ name: "DATABASE_URL", databaseId: "db-1", key: "uri" }],
        kvRefs: [{ name: "CACHE_URL", kvStoreId: "kv-1", key: "uri" }],
      }),
    );
    expect(await screen.findByText(/Created app-3/)).toBeTruthy();
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  });

  it.each([
    ["a malformed value line", "Values", "NOEQ", /Values.*line 1/],
    ["a secret reference to latest", "Secret references", "KEY=api-key:latest", /Secret references.*line 1/],
    ["a secret reference without a version", "Secret references", "KEY=api-key", /Secret references.*line 1/],
    ["a malformed database reference", "Database references", "DATABASE_URL=db-1", /Database references.*line 1/],
    ["a malformed KV reference", "KV references", "CACHE_URL=kv-1", /KV references.*line 1/],
  ])("rejects %s before calling the server", async (_label, field, text, message) => {
    const clients = createMockApiClients();
    const user = userEvent.setup();
    renderList(clients);
    await screen.findByText("app-2");

    const dialog = await openCreateDialog(user);
    await user.type(within(dialog).getByLabelText("Config name"), "app");
    await user.type(within(dialog).getByLabelText(field), text);
    await user.click(within(dialog).getByRole("button", { name: "Create revision" }));

    expect(await screen.findByText(message)).toBeTruthy();
    expect(clients.configAdmin.createConfigRevision).not.toHaveBeenCalled();
  });

  it("rejects a name used in both a database and a KV reference", async () => {
    const clients = createMockApiClients();
    const user = userEvent.setup();
    renderList(clients);
    await screen.findByText("app-2");

    const dialog = await openCreateDialog(user);
    await user.type(within(dialog).getByLabelText("Config name"), "app");
    await user.type(within(dialog).getByLabelText("Database references"), "URL=db-1:uri");
    await user.type(within(dialog).getByLabelText("KV references"), "URL=kv-1:uri");
    await user.click(within(dialog).getByRole("button", { name: "Create revision" }));

    expect(await screen.findByText(/URL.*more than one/)).toBeTruthy();
    expect(clients.configAdmin.createConfigRevision).not.toHaveBeenCalled();
  });

  it("rejects a name used in both values and a secret reference", async () => {
    const clients = createMockApiClients();
    const user = userEvent.setup();
    renderList(clients);
    await screen.findByText("app-2");

    const dialog = await openCreateDialog(user);
    await user.type(within(dialog).getByLabelText("Config name"), "app");
    await user.type(within(dialog).getByLabelText("Values"), "K=1");
    await user.type(within(dialog).getByLabelText("Secret references"), "K=api-key:1");
    await user.click(within(dialog).getByRole("button", { name: "Create revision" }));

    expect(await screen.findByText(/K.*more than one/)).toBeTruthy();
    expect(clients.configAdmin.createConfigRevision).not.toHaveBeenCalled();
  });

  it("disables creating until a name and at least one entry are given", async () => {
    const user = userEvent.setup();
    renderList(createMockApiClients());
    await screen.findByText("app-2");

    const dialog = await openCreateDialog(user);
    const button = within(dialog).getByRole("button", { name: "Create revision" }) as HTMLButtonElement;
    expect(button.disabled).toBe(true);
    await user.type(within(dialog).getByLabelText("Config name"), "app");
    expect(button.disabled).toBe(true);
    await user.type(within(dialog).getByLabelText("Values"), "A=1");
    expect(button.disabled).toBe(false);
  });

  it("deletes a revision only after its name is typed, and shows the server's reason when refused", async () => {
    const clients = createMockApiClients({
      deleteConfigRevision: vi
        .fn()
        .mockRejectedValueOnce(new Error("referenced by release rel-1"))
        .mockResolvedValue({}),
    });
    const user = userEvent.setup();
    renderList(clients);
    await screen.findByText("app-2");

    await chooseRowAction(user, "Delete");
    const dialog = await screen.findByRole("alertdialog");
    const confirm = within(dialog).getByRole("button", { name: "Delete revision" }) as HTMLButtonElement;
    expect(confirm.disabled).toBe(true);
    await user.type(within(dialog).getByLabelText(/Type the revision name/), "app-2");
    await user.click(confirm);

    expect(await screen.findByText(/referenced by release rel-1/)).toBeTruthy();
    expect(clients.configAdmin.deleteConfigRevision).toHaveBeenCalledWith({
      projectId: "project-1",
      environmentId: "env-1",
      configRevisionName: "app-2",
    });
  });

  it("shows an empty state when the environment has no configs", async () => {
    renderList(createMockApiClients({ listConfigRevisions: vi.fn().mockResolvedValue({ configRevisions: [] }) }));

    expect(await screen.findByText("No configs yet")).toBeTruthy();
  });

  it("offers a retry when the list fails to load", async () => {
    const list = vi
      .fn()
      .mockRejectedValueOnce(new Error("boom"))
      .mockResolvedValue({ configRevisions: [revision()] });
    renderList(createMockApiClients({ listConfigRevisions: list }));

    await userEvent.setup().click(await screen.findByRole("button", { name: "Retry" }));

    expect(await screen.findByText("app-2")).toBeTruthy();
  });

  it("filters the table by the ?q= query param", async () => {
    const list = vi
      .fn()
      .mockResolvedValue({ configRevisions: [revision(), revision({ name: "db-1", configName: "db", revision: 1 })] });
    renderList(createMockApiClients({ listConfigRevisions: list }), "/?q=db-1");

    expect(await screen.findByText("db-1")).toBeTruthy();
    expect(screen.queryByText("app-2")).toBeNull();
  });

  it("shows when each revision was created, and sorts by it", async () => {
    const user = userEvent.setup();
    const clients = createMockApiClients({
      listConfigRevisions: vi.fn().mockResolvedValue({
        configRevisions: [
          revision({ name: "app-1", revision: 1, createTime: { seconds: 1_700_000_000n, nanos: 0 } }),
          revision({ name: "app-2", revision: 2, createTime: { seconds: 1_800_000_000n, nanos: 0 } }),
        ],
      }),
    });
    renderList(clients);

    const header = await screen.findByRole("columnheader", { name: /Created/ });
    await user.click(within(header).getByRole("button"));
    await user.click(within(header).getByRole("button"));

    const rows = screen.getAllByRole("row").slice(1);
    expect(rows[0].textContent).toContain("app-2");
    expect(rows[1].textContent).toContain("app-1");
  });
});
