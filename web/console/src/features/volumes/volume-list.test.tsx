import { type ApiClients, ResourcePhase, VolumeAccessMode } from "@minerva/api-client";
import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { CurrentProjectProvider } from "../../lib/current-project-context";
import { renderFeature } from "../../test/render-feature";
import { VolumeList } from "./volume-list";

const ENVIRONMENTS = [{ environmentId: "env-1", projectId: "project-1", name: "production" }];

const volume = (overrides: Record<string, unknown> = {}) => ({
  volumeId: "vol-1",
  projectId: "project-1",
  environmentId: "env-1",
  name: "uploads",
  displayName: "Uploads",
  sizeGb: 5,
  capacityGb: 5,
  deletionProtection: true,
  usedBy: ["app-aaaaaaaaaa"],
  etag: "etag-1",
  status: { phase: ResourcePhase.AVAILABLE },
  ...overrides,
});

function createMockApiClients(overrides: Record<string, unknown> = {}): ApiClients {
  return {
    projectAdmin: { listEnvironments: vi.fn().mockResolvedValue({ environments: ENVIRONMENTS }) },
    volumeAdmin: {
      listVolumes: vi.fn().mockResolvedValue({ volumes: [volume()], nextPageToken: "" }),
      createVolume: vi.fn().mockResolvedValue(volume({ volumeId: "vol-2", name: "cache" })),
      updateVolume: vi.fn().mockResolvedValue(volume()),
      deleteVolume: vi.fn().mockResolvedValue({}),
      ...overrides,
    },
  } as unknown as ApiClients;
}

function renderList(clients: ApiClients) {
  return renderFeature(
    <CurrentProjectProvider projectId="project-1" environmentId="env-1">
      <VolumeList apiClients={clients} />
    </CurrentProjectProvider>,
  );
}

describe("VolumeList", () => {
  beforeEach(() => {
    window.localStorage.clear();
  });

  it("lists Volumes with size, protection and who mounts them", async () => {
    renderList(createMockApiClients());

    const row = (await screen.findByText("Uploads")).closest("tr") as HTMLElement;
    expect(within(row).getByText("5 GiB")).toBeTruthy();
    expect(within(row).getByText("Protected")).toBeTruthy();
    expect(within(row).getByText("app-aaaaaaaaaa")).toBeTruthy();
  });

  it("creates a Volume with the typed name and size", async () => {
    const clients = createMockApiClients();
    const user = userEvent.setup();
    renderList(clients);

    await user.click(await screen.findByRole("button", { name: "Create volume" }));
    const dialog = await screen.findByRole("dialog");
    await user.type(within(dialog).getByLabelText("Name"), "cache");
    await user.clear(within(dialog).getByLabelText("Size (GiB)"));
    await user.type(within(dialog).getByLabelText("Size (GiB)"), "3");
    await user.click(within(dialog).getByRole("button", { name: "Create" }));

    await waitFor(() =>
      expect(clients.volumeAdmin.createVolume).toHaveBeenCalledWith(
        expect.objectContaining({ projectId: "project-1", environmentId: "env-1", name: "cache", sizeGb: 3 }),
      ),
    );
  });

  it("creates a shared (ReadWriteMany) Volume when chosen and warns about file locks", async () => {
    const clients = createMockApiClients();
    const user = userEvent.setup();
    renderList(clients);

    await user.click(await screen.findByRole("button", { name: "Create volume" }));
    const dialog = await screen.findByRole("dialog");
    await user.type(within(dialog).getByLabelText("Name"), "shared");
    await user.click(within(dialog).getByRole("combobox", { name: "Access mode" }));
    await user.click(await screen.findByRole("option", { name: /Shared/ }));
    expect(within(dialog).getByText(/file locks do not work/i)).toBeTruthy();
    await user.click(within(dialog).getByRole("button", { name: "Create" }));

    await waitFor(() =>
      expect(clients.volumeAdmin.createVolume).toHaveBeenCalledWith(
        expect.objectContaining({ name: "shared", accessMode: VolumeAccessMode.READ_WRITE_MANY }),
      ),
    );
  });

  it("shows the access mode of each Volume", async () => {
    renderList(
      createMockApiClients({
        listVolumes: vi.fn().mockResolvedValue({
          volumes: [volume({ accessMode: VolumeAccessMode.READ_WRITE_MANY })],
          nextPageToken: "",
        }),
      }),
    );

    const row = (await screen.findByText("Uploads")).closest("tr") as HTMLElement;
    expect(within(row).getByText("Shared (RWX)")).toBeTruthy();
  });

  it("does not call the server for a size above the limit", async () => {
    const clients = createMockApiClients();
    const user = userEvent.setup();
    renderList(clients);

    await user.click(await screen.findByRole("button", { name: "Create volume" }));
    const dialog = await screen.findByRole("dialog");
    await user.type(within(dialog).getByLabelText("Name"), "big");
    await user.clear(within(dialog).getByLabelText("Size (GiB)"));
    await user.type(within(dialog).getByLabelText("Size (GiB)"), "11");
    await user.click(within(dialog).getByRole("button", { name: "Create" }));

    expect(await within(dialog).findByRole("alert")).toBeTruthy();
    expect(clients.volumeAdmin.createVolume).not.toHaveBeenCalled();
  });

  it("grows a Volume sending the etag it read", async () => {
    const clients = createMockApiClients();
    const user = userEvent.setup();
    renderList(clients);

    const row = (await screen.findByText("Uploads")).closest("tr") as HTMLElement;
    await user.click(within(row).getByRole("button", { name: "Actions for uploads" }));
    await user.click(await screen.findByRole("menuitem", { name: "Edit" }));
    const dialog = await screen.findByRole("dialog");
    await user.clear(within(dialog).getByLabelText("Size (GiB)"));
    await user.type(within(dialog).getByLabelText("Size (GiB)"), "8");
    await user.click(within(dialog).getByRole("button", { name: "Save" }));

    await waitFor(() =>
      expect(clients.volumeAdmin.updateVolume).toHaveBeenCalledWith(
        expect.objectContaining({
          volumeId: "vol-1",
          resource: expect.objectContaining({ sizeGb: 8, etag: "etag-1" }),
          updateMask: { paths: expect.arrayContaining(["sizeGb"]) },
        }),
      ),
    );
  });

  // A disabled menu item takes no pointer events, so a tooltip would never show.
  it("says why a Volume in use cannot be deleted", async () => {
    const user = userEvent.setup();
    renderList(
      createMockApiClients({
        listVolumes: vi.fn().mockResolvedValue({ volumes: [volume({ deletionProtection: false })] }),
      }),
    );

    await user.click(await screen.findByRole("button", { name: "Actions for uploads" }));

    const item = await screen.findByRole("menuitem", { name: /^Delete/ });
    expect(item.textContent).toContain("Remove the mount from the Application or Job first");
    expect(item.getAttribute("aria-disabled")).toBe("true");
  });

  it("asks for the name before deleting, and says the data is lost", async () => {
    const clients = createMockApiClients({
      listVolumes: vi.fn().mockResolvedValue({ volumes: [volume({ deletionProtection: false, usedBy: [] })] }),
    });
    const user = userEvent.setup();
    renderList(clients);

    const row = (await screen.findByText("Uploads")).closest("tr") as HTMLElement;
    await user.click(within(row).getByRole("button", { name: "Actions for uploads" }));
    await user.click(await screen.findByRole("menuitem", { name: "Delete" }));
    const dialog = await screen.findByRole("alertdialog");
    expect(within(dialog).getByText(/no backup/i)).toBeTruthy();
    await user.type(within(dialog).getByRole("textbox"), "uploads");
    await user.click(within(dialog).getByRole("button", { name: "Delete volume" }));

    await waitFor(() =>
      expect(clients.volumeAdmin.deleteVolume).toHaveBeenCalledWith({
        projectId: "project-1",
        environmentId: "env-1",
        volumeId: "vol-1",
      }),
    );
  });

  it("shows a pending Volume as waiting for its first use, not as an error", async () => {
    renderList(
      createMockApiClients({
        listVolumes: vi.fn().mockResolvedValue({
          volumes: [volume({ status: { phase: ResourcePhase.IN_PROGRESS, reason: "WaitingForFirstConsumer" } })],
        }),
      }),
    );

    expect(await screen.findByText("Waiting for first use")).toBeTruthy();
  });
});
