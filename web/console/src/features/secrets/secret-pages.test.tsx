import { SecretVersionState } from "@minerva/api-client";
import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it, vi } from "vitest";
import {
  createMockApiClients,
  PROJECT_ID,
  renderSecrets,
  SECRET_ROUTE,
  secret,
  target,
  version,
} from "./test-fixtures";

describe("SecretList", () => {
  it("lists the secrets without reading any value", async () => {
    const apiClients = renderSecrets(createMockApiClients());

    expect(await screen.findByRole("link", { name: "db-password" })).toBeTruthy();
    expect(apiClients.secretAdmin.accessSecretVersion).not.toHaveBeenCalled();
  });

  it("follows the page tokens", async () => {
    const listSecrets = vi
      .fn()
      .mockResolvedValueOnce({ secrets: [secret()], nextPageToken: "n" })
      .mockResolvedValueOnce({
        secrets: [secret({ secretId: "sec-bbbbbbbbbb", name: "api-key" })],
        nextPageToken: "",
      });
    renderSecrets(createMockApiClients({ listSecrets }));

    expect(await screen.findByRole("link", { name: "api-key" })).toBeTruthy();
    expect(listSecrets).toHaveBeenLastCalledWith({ projectId: PROJECT_ID, showDeleted: false, pageToken: "n" });
  });

  it("creates a secret by name", async () => {
    const user = userEvent.setup();
    const apiClients = renderSecrets(createMockApiClients({ listSecrets: vi.fn().mockResolvedValue({ secrets: [] }) }));

    await user.click((await screen.findAllByRole("button", { name: "Create secret" }))[0]);
    const dialog = await screen.findByRole("dialog");
    await user.type(within(dialog).getByLabelText("Name"), "db-password");
    await user.click(within(dialog).getByRole("button", { name: "Create" }));

    await waitFor(() =>
      expect(apiClients.secretAdmin.createSecret).toHaveBeenCalledWith({
        projectId: PROJECT_ID,
        name: "db-password",
        description: "",
      }),
    );
  });
});

describe("SecretDetail", () => {
  it("reads a value only when asked to copy it, and never renders it", async () => {
    const user = userEvent.setup();
    const writeText = vi.spyOn(navigator.clipboard, "writeText").mockResolvedValue(undefined);
    const apiClients = renderSecrets(createMockApiClients(), SECRET_ROUTE);

    const button = await screen.findByRole("button", { name: "Copy latest value" });
    expect(apiClients.secretAdmin.accessSecretVersion).not.toHaveBeenCalled();
    await user.click(button);

    await waitFor(() => expect(writeText).toHaveBeenCalledWith("s3cret-value"));
    expect(apiClients.secretAdmin.accessSecretVersion).toHaveBeenCalledWith({
      projectId: PROJECT_ID,
      secretName: "db-password",
      version: 0,
    });
    expect(document.body.innerHTML).not.toContain("s3cret-value");
  });

  it("clears the typed value once the version is sent", async () => {
    const user = userEvent.setup();
    const apiClients = renderSecrets(createMockApiClients(), SECRET_ROUTE);

    await user.click(await screen.findByRole("button", { name: "Add version" }));
    await user.type(within(await screen.findByRole("dialog")).getByLabelText("Value"), "typed-secret");
    await user.click(within(screen.getByRole("dialog")).getByRole("button", { name: "Add" }));

    await waitFor(() =>
      expect(apiClients.secretAdmin.addSecretVersion).toHaveBeenCalledWith({
        ...target,
        data: new TextEncoder().encode("typed-secret"),
      }),
    );
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    await user.click(screen.getByRole("button", { name: "Add version" }));
    const reopened = within(await screen.findByRole("dialog")).getByLabelText("Value") as HTMLTextAreaElement;
    expect(reopened.value).toBe("");
  });

  it("asks before destroying a version", async () => {
    const user = userEvent.setup();
    const apiClients = renderSecrets(createMockApiClients(), SECRET_ROUTE);

    await user.click((await screen.findAllByRole("button", { name: "Destroy" }))[0]);
    expect(apiClients.secretAdmin.destroySecretVersion).not.toHaveBeenCalled();
    await user.click(within(await screen.findByRole("alertdialog")).getByRole("button", { name: "Destroy" }));

    await waitFor(() =>
      expect(apiClients.secretAdmin.destroySecretVersion).toHaveBeenCalledWith({ ...target, version: 2 }),
    );
  });

  it("offers nothing but its state for a destroyed version", async () => {
    renderSecrets(
      createMockApiClients({
        listSecretVersions: vi.fn().mockResolvedValue({ versions: [version(1, SecretVersionState.DESTROYED)] }),
      }),
      SECRET_ROUTE,
    );

    expect(await screen.findByText("Destroyed")).toBeTruthy();
    expect(screen.queryByRole("button", { name: "Copy value" })).toBeNull();
    expect(screen.queryByRole("button", { name: "Destroy" })).toBeNull();
  });

  it("shows a deleted secret as restorable and lists no versions", async () => {
    const user = userEvent.setup();
    const deleted = secret({
      deleteTime: { seconds: 1_800_000_000n, nanos: 0 } as never,
      purgeTime: { seconds: 1_800_600_000n, nanos: 0 } as never,
    });
    const apiClients = renderSecrets(
      createMockApiClients({ getSecret: vi.fn().mockResolvedValue(deleted) }),
      SECRET_ROUTE,
    );

    await user.click(await screen.findByRole("button", { name: "Restore" }));

    await waitFor(() => expect(apiClients.secretAdmin.restoreSecret).toHaveBeenCalledWith(target));
    expect(apiClients.secretAdmin.listSecretVersions).not.toHaveBeenCalled();
  });
});
