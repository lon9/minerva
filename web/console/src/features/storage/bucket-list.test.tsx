import type { ApiClients } from "@minerva/api-client";
import { act, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { Route, Routes } from "react-router-dom";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { CurrentProjectProvider } from "../../lib/current-project-context";
import { publishNotification } from "../../lib/live-refetch";
import { renderFeature } from "../../test/render-feature";
import { BucketList } from "./bucket-list";

function createMockApiClients(overrides: Record<string, unknown> = {}): ApiClients {
  return {
    storageAdmin: {
      listBuckets: vi.fn().mockResolvedValue({ buckets: [] }),
      createBucket: vi.fn().mockResolvedValue({}),
      deleteBucket: vi.fn().mockResolvedValue({}),
      restoreBucket: vi.fn().mockResolvedValue({}),
      getLimits: vi.fn().mockResolvedValue({ limits: [{ resource: "buckets", limit: 50, used: 3 }] }),
      ...overrides,
    } as any,
  } as unknown as ApiClients;
}

function renderList(clients: ApiClients, projectId = "project-1") {
  return renderFeature(
    <CurrentProjectProvider projectId={projectId}>
      <Routes>
        <Route path="/o/:org/p/:project/storage" element={<BucketList apiClients={clients} />} />
      </Routes>
    </CurrentProjectProvider>,
    { route: "/o/acme-o1/p/web-p1/storage" },
  );
}

const bucket = (overrides: Record<string, unknown> = {}) => ({
  projectId: "project-1",
  name: "assets",
  environmentRef: "",
  physicalName: "bkt-1",
  versioningEnabled: true,
  conditions: [],
  ...overrides,
});

async function openCreateDialog(user: ReturnType<typeof userEvent.setup>) {
  await user.click(await screen.findByRole("button", { name: "Create bucket" }));
  return screen.findByRole("dialog");
}

async function chooseRowAction(user: ReturnType<typeof userEvent.setup>, item: string): Promise<void> {
  await user.click((await screen.findAllByRole("button", { name: /^Actions for / }))[0]);
  await user.click(await screen.findByRole("menuitem", { name: item }));
}

describe("BucketList", () => {
  beforeEach(() => {
    window.localStorage.clear();
  });

  it("shows when each bucket was created", async () => {
    renderList(
      createMockApiClients({
        listBuckets: vi
          .fn()
          .mockResolvedValue({ buckets: [bucket({ createTime: { seconds: 1_700_000_000n, nanos: 0 } })] }),
      }),
    );

    await screen.findByText("assets");
    const table = within(screen.getByRole("table"));
    expect(table.getByRole("columnheader", { name: /Created/ })).toBeTruthy();
    expect(table.getByText((_, el) => el?.tagName === "TIME")).toBeTruthy();
  });

  it("lists the project's buckets with their status", async () => {
    const clients = createMockApiClients({
      listBuckets: vi.fn().mockResolvedValue({
        buckets: [bucket(), bucket({ name: "logs", physicalName: "", versioningEnabled: false })],
      }),
    });

    renderList(clients);

    expect(await screen.findByText("assets")).toBeTruthy();
    expect(screen.getByText("logs")).toBeTruthy();
    const table = within(screen.getByRole("table"));
    expect(table.getByText("Ready")).toBeTruthy();
    expect(table.getByText("Provisioning")).toBeTruthy();
    expect(clients.storageAdmin.listBuckets).toHaveBeenCalledWith({ projectId: "project-1" });
  });

  it("narrows the list with the status filter", async () => {
    const user = userEvent.setup();
    renderList(
      createMockApiClients({
        listBuckets: vi.fn().mockResolvedValue({
          buckets: [bucket(), bucket({ name: "logs", physicalName: "", versioningEnabled: false })],
        }),
      }),
    );

    expect(await screen.findByText("2 of 2")).toBeTruthy();
    await user.selectOptions(screen.getByRole("combobox", { name: "Status" }), "provisioning");

    expect(screen.getByText("logs")).toBeTruthy();
    expect(screen.queryByText("assets")).toBeNull();
    expect(screen.getByText("1 of 2")).toBeTruthy();
  });

  it("shows how many buckets the project has against its limit", async () => {
    const clients = createMockApiClients();

    renderList(clients);

    expect(await screen.findByText("Buckets 3 / 50")).toBeTruthy();
    expect(clients.storageAdmin.getLimits).toHaveBeenCalledWith({ projectId: "project-1" });
  });

  it("still renders the list when the limits cannot be read", async () => {
    const clients = createMockApiClients({
      getLimits: vi.fn().mockRejectedValue(new Error("denied")),
      listBuckets: vi.fn().mockResolvedValue({ buckets: [bucket()] }),
    });

    renderList(clients);

    expect(await screen.findByText("assets")).toBeTruthy();
    expect(screen.queryByText(/Buckets \d+ \//)).toBeNull();
  });

  it("filters the buckets by name through the URL", async () => {
    const user = userEvent.setup();
    const clients = createMockApiClients({
      listBuckets: vi.fn().mockResolvedValue({ buckets: [bucket(), bucket({ name: "logs" })] }),
    });
    renderList(clients);
    await screen.findByText("assets");

    await user.type(screen.getByRole("searchbox", { name: "Filter buckets" }), "log");

    expect(screen.queryByText("assets")).toBeNull();
    expect(screen.getByText("logs")).toBeTruthy();
    expect(screen.getByTestId("location").textContent).toContain("q=log");
  });

  it("links a ready bucket to its object browser", async () => {
    const clients = createMockApiClients({ listBuckets: vi.fn().mockResolvedValue({ buckets: [bucket()] }) });

    renderList(clients);

    const link = await screen.findByRole("link", { name: "assets" });
    expect(link.getAttribute("href")).toBe("/o/acme-o1/p/web-p1/storage/assets");
  });

  it("does not link a bucket that has no storage behind it yet or is pending deletion", async () => {
    const clients = createMockApiClients({
      listBuckets: vi.fn().mockResolvedValue({
        buckets: [
          bucket({ name: "provisioning", physicalName: "" }),
          bucket({ name: "going-away", deleteRequestTime: { seconds: 1n } }),
        ],
      }),
    });

    renderList(clients);

    await screen.findByText("provisioning");
    expect(screen.queryByRole("link", { name: "provisioning" })).toBeNull();
    expect(screen.queryByRole("link", { name: "going-away" })).toBeNull();
  });

  it("shows a pending-deletion bucket with Restore instead of Delete", async () => {
    const clients = createMockApiClients({
      listBuckets: vi.fn().mockResolvedValue({
        buckets: [bucket({ deleteRequestTime: { seconds: 1700000000n, nanos: 0 } })],
      }),
    });

    renderList(clients);

    expect(await within(await screen.findByRole("table")).findByText("Pending deletion")).toBeTruthy();
    expect(screen.getByRole("button", { name: "Restore" })).toBeTruthy();
    expect(screen.queryByRole("button", { name: "Delete" })).toBeNull();
  });

  it("surfaces a failed condition's reason on the bucket", async () => {
    const clients = createMockApiClients({
      listBuckets: vi.fn().mockResolvedValue({
        buckets: [
          bucket({
            physicalName: "",
            conditions: [{ type: "Ready", status: "False", reason: "ProvisionFailed", message: "s3 down" }],
          }),
        ],
      }),
    });

    renderList(clients);

    expect(await screen.findByText("ProvisionFailed: s3 down")).toBeTruthy();
  });

  it("shows an empty state when there are no buckets", async () => {
    renderList(createMockApiClients());

    expect(await screen.findByText("No buckets yet")).toBeTruthy();
  });

  it("offers a retry when the buckets fail to load", async () => {
    const user = userEvent.setup();
    const listBuckets = vi
      .fn()
      .mockRejectedValueOnce(new Error("boom"))
      .mockResolvedValue({ buckets: [bucket()] });
    renderList(createMockApiClients({ listBuckets }));

    await user.click(await screen.findByRole("button", { name: "Retry" }));

    expect(await screen.findByText("assets")).toBeTruthy();
  });

  it("creates a bucket from the dialog, reports it and refreshes the list", async () => {
    const user = userEvent.setup();
    const clients = createMockApiClients();
    renderList(clients);

    const dialog = await openCreateDialog(user);
    await user.type(within(dialog).getByLabelText("Bucket name"), "uploads");
    await user.click(within(dialog).getByRole("button", { name: "Create" }));

    await waitFor(() =>
      expect(clients.storageAdmin.createBucket).toHaveBeenCalledWith({ projectId: "project-1", name: "uploads" }),
    );
    expect(await screen.findByText("Bucket created")).toBeTruthy();
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    await waitFor(() => expect(clients.storageAdmin.listBuckets).toHaveBeenCalledTimes(2));
  });

  it("does not submit an empty bucket name", async () => {
    const user = userEvent.setup();
    const clients = createMockApiClients();
    renderList(clients);

    const dialog = await openCreateDialog(user);

    expect((within(dialog).getByRole("button", { name: "Create" }) as HTMLButtonElement).disabled).toBe(true);
    expect(clients.storageAdmin.createBucket).not.toHaveBeenCalled();
  });

  it("shows the server's error inside the dialog when creation fails", async () => {
    const user = userEvent.setup();
    const clients = createMockApiClients({
      createBucket: vi.fn().mockRejectedValue(new Error("bucket quota exceeded")),
    });
    renderList(clients);

    const dialog = await openCreateDialog(user);
    await user.type(within(dialog).getByLabelText("Bucket name"), "uploads");
    await user.click(within(dialog).getByRole("button", { name: "Create" }));

    expect(await within(dialog).findByText(/bucket quota exceeded/)).toBeTruthy();
    // A failed submit is about the whole form, not the name field.
    expect(dialog.querySelector('[aria-invalid="true"]')).toBeNull();
  });

  it("deletes a bucket only after its name is typed to confirm", async () => {
    const user = userEvent.setup();
    const clients = createMockApiClients({ listBuckets: vi.fn().mockResolvedValue({ buckets: [bucket()] }) });
    renderList(clients);

    await chooseRowAction(user, "Delete");
    const dialog = await screen.findByRole("alertdialog");
    const confirm = within(dialog).getByRole("button", { name: "Delete bucket" }) as HTMLButtonElement;
    expect(confirm.disabled).toBe(true);
    expect(clients.storageAdmin.deleteBucket).not.toHaveBeenCalled();

    await user.type(within(dialog).getByLabelText(/Type the bucket name/), "assets");
    await user.click(confirm);

    await waitFor(() =>
      expect(clients.storageAdmin.deleteBucket).toHaveBeenCalledWith({ projectId: "project-1", bucketName: "assets" }),
    );
    expect(await screen.findByText("Bucket deleted")).toBeTruthy();
  });

  it("restores a bucket pending deletion", async () => {
    const user = userEvent.setup();
    const clients = createMockApiClients({
      listBuckets: vi.fn().mockResolvedValue({
        buckets: [bucket({ deleteRequestTime: { seconds: 1700000000n, nanos: 0 } })],
      }),
    });
    renderList(clients);

    await user.click(await screen.findByRole("button", { name: "Restore" }));

    await waitFor(() =>
      expect(clients.storageAdmin.restoreBucket).toHaveBeenCalledWith({ projectId: "project-1", bucketName: "assets" }),
    );
    expect(await screen.findByText("Bucket restored")).toBeTruthy();
  });

  it("reports a failed restore in a toast", async () => {
    const user = userEvent.setup();
    const clients = createMockApiClients({
      listBuckets: vi.fn().mockResolvedValue({
        buckets: [bucket({ deleteRequestTime: { seconds: 1700000000n, nanos: 0 } })],
      }),
      restoreBucket: vi.fn().mockRejectedValue(new Error("grace period over")),
    });
    renderList(clients);

    await user.click(await screen.findByRole("button", { name: "Restore" }));

    expect(await screen.findByText(/grace period over/)).toBeTruthy();
  });

  describe("live refresh (ADR-0102)", () => {
    it("polls a Provisioning bucket until storage-controller makes it Ready", async () => {
      const listBuckets = vi
        .fn()
        .mockResolvedValueOnce({ buckets: [bucket({ physicalName: "" })] })
        .mockResolvedValue({ buckets: [bucket()] });
      renderList(createMockApiClients({ listBuckets }));
      expect(await within(await screen.findByRole("table")).findByText("Provisioning")).toBeTruthy();

      expect(await within(screen.getByRole("table")).findByText("Ready", {}, { timeout: 3000 })).toBeTruthy();
      expect(listBuckets).toHaveBeenCalledTimes(2);
    });

    it("refetches when a notification names a bucket", async () => {
      const listBuckets = vi.fn().mockResolvedValue({ buckets: [bucket()] });
      renderList(createMockApiClients({ listBuckets }));
      await within(await screen.findByRole("table")).findByText("Ready");

      act(() => publishNotification({ bucket_name: "assets" }));

      await waitFor(() => expect(listBuckets).toHaveBeenCalledTimes(2));
    });
  });
});
