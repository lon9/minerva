import { KVEvictionPolicy, KVPlan } from "@minerva/api-client";
import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it, vi } from "vitest";
import { createMockApiClients, kvStore, renderKV, STORE_ROUTE, scope, target } from "./test-fixtures";

describe("KVList", () => {
  it("lists the KV stores of the environment with their endpoint", async () => {
    const apiClients = renderKV(createMockApiClients());

    expect(await screen.findByRole("link", { name: "cache" })).toBeTruthy();
    expect(screen.getByText("kv-1:6379")).toBeTruthy();
    expect(apiClients.kvAdmin.listKVStores).toHaveBeenCalledWith(scope);
  });

  it("creates a KV store with the chosen plan after warning that contents are lost", async () => {
    const user = userEvent.setup();
    const apiClients = renderKV(createMockApiClients({ listKVStores: vi.fn().mockResolvedValue({ kvStores: [] }) }));

    await user.click((await screen.findAllByRole("button", { name: "Create KV store" }))[0]);
    const dialog = await screen.findByRole("dialog");
    expect(within(dialog).getByText(/Everything in it is lost when it restarts/)).toBeTruthy();
    await user.type(within(dialog).getByLabelText("Display name"), "cache");
    await user.type(within(dialog).getByLabelText("Name"), "cache");
    await user.click(within(dialog).getByRole("button", { name: "Create" }));

    await waitFor(() =>
      expect(apiClients.kvAdmin.createKVStore).toHaveBeenCalledWith({
        ...scope,
        name: "cache",
        displayName: "cache",
        plan: KVPlan.KV_PLAN_NANO,
        evictionPolicy: KVEvictionPolicy.KV_EVICTION_POLICY_ALLKEYS_LRU,
      }),
    );
  });
});

describe("KVDetail", () => {
  it("asks before stopping, because stopping loses the contents", async () => {
    const user = userEvent.setup();
    const apiClients = renderKV(createMockApiClients(), STORE_ROUTE);

    await user.click(await screen.findByRole("button", { name: "Stop" }));
    expect(apiClients.kvAdmin.stopKVStore).not.toHaveBeenCalled();
    const dialog = await screen.findByRole("alertdialog");
    expect(within(dialog).getByText(/everything stored in it is lost/)).toBeTruthy();
    await user.click(within(dialog).getByRole("button", { name: "Stop" }));

    await waitFor(() => expect(apiClients.kvAdmin.stopKVStore).toHaveBeenCalledWith(target));
  });

  it("starts a stopped KV store without asking", async () => {
    const user = userEvent.setup();
    const apiClients = renderKV(
      createMockApiClients({ getKVStore: vi.fn().mockResolvedValue(kvStore({ suspended: true })) }),
      STORE_ROUTE,
    );

    await user.click(await screen.findByRole("button", { name: "Start" }));

    await waitFor(() => expect(apiClients.kvAdmin.startKVStore).toHaveBeenCalledWith(target));
  });
});

describe("KVConnection", () => {
  const route = `${STORE_ROUTE}/connection`;

  it("shows the connection info without any password and does not read credentials", async () => {
    const apiClients = renderKV(createMockApiClients(), route);

    expect(await screen.findByText("rediss://app@kv-1:6379")).toBeTruthy();
    expect(apiClients.kvAdmin.readKVCredentials).not.toHaveBeenCalled();
    expect(document.body.textContent).not.toContain("s3cret-pw");
  });

  it("reads the password only when asked to copy it, and never renders it", async () => {
    const user = userEvent.setup();
    const writeText = vi.spyOn(navigator.clipboard, "writeText").mockResolvedValue(undefined);
    const apiClients = renderKV(createMockApiClients(), route);
    await screen.findByText("rediss://app@kv-1:6379");

    await user.click(screen.getByRole("button", { name: "Copy password" }));

    await waitFor(() => expect(writeText).toHaveBeenCalledWith("s3cret-pw"));
    expect(apiClients.kvAdmin.readKVCredentials).toHaveBeenCalledTimes(1);
    expect(apiClients.kvAdmin.readKVCredentials).toHaveBeenCalledWith(target);
    expect(document.body.textContent).not.toContain("s3cret-pw");
  });

  it("rotates only after a confirmation that says the contents are lost", async () => {
    const user = userEvent.setup();
    const apiClients = renderKV(
      createMockApiClients({
        rotateKVCredentials: vi.fn().mockResolvedValue({ referencingConfigRevisions: ["cfg-7"] }),
      }),
      route,
    );
    await screen.findByText("rediss://app@kv-1:6379");

    await user.click(screen.getByRole("button", { name: "Rotate password" }));
    expect(apiClients.kvAdmin.rotateKVCredentials).not.toHaveBeenCalled();
    const dialog = await screen.findByRole("alertdialog");
    expect(within(dialog).getByText(/everything stored in it is lost/)).toBeTruthy();
    await user.click(within(dialog).getByRole("button", { name: "Rotate password" }));

    await waitFor(() => expect(apiClients.kvAdmin.rotateKVCredentials).toHaveBeenCalledWith(target));
    expect(await screen.findByText(/cfg-7/)).toBeTruthy();
  });
});

describe("KVSettings", () => {
  const route = `${STORE_ROUTE}/settings`;

  it("saves a rename directly, naming only that field", async () => {
    const user = userEvent.setup();
    const apiClients = renderKV(createMockApiClients(), route);

    const input = await screen.findByLabelText("Display name");
    await user.clear(input);
    await user.type(input, "sessions");
    await user.click(screen.getByRole("button", { name: "Save settings" }));

    await waitFor(() =>
      expect(apiClients.kvAdmin.updateKVStore).toHaveBeenCalledWith({
        ...target,
        resource: { displayName: "sessions", etag: "etag-1" },
        updateMask: { paths: ["display_name"] },
      }),
    );
  });

  it("asks before a plan change, since it recreates the Pod and loses the contents", async () => {
    const user = userEvent.setup();
    const apiClients = renderKV(createMockApiClients(), route);

    await user.click(await screen.findByLabelText("Plan"));
    await user.click(await screen.findByRole("option", { name: /Medium/ }));
    expect(screen.getByText(/Saving this change restarts the KV store/)).toBeTruthy();
    await user.click(screen.getByRole("button", { name: "Save settings" }));
    expect(apiClients.kvAdmin.updateKVStore).not.toHaveBeenCalled();
    const dialog = await screen.findByRole("alertdialog");
    await user.click(within(dialog).getByRole("button", { name: "Apply and restart" }));

    await waitFor(() =>
      expect(apiClients.kvAdmin.updateKVStore).toHaveBeenCalledWith({
        ...target,
        resource: { plan: KVPlan.KV_PLAN_MEDIUM, etag: "etag-1" },
        updateMask: { paths: ["plan"] },
      }),
    );
  });

  it("deletes only after typing the name", async () => {
    const user = userEvent.setup();
    const apiClients = renderKV(createMockApiClients(), route);

    await user.click(await screen.findByRole("button", { name: "Delete KV store" }));
    const dialog = await screen.findByRole("alertdialog");
    const confirm = within(dialog).getByRole("button", { name: "Delete KV store" });
    expect((confirm as HTMLButtonElement).disabled).toBe(true);
    await user.type(within(dialog).getByRole("textbox"), "cache");
    await user.click(confirm);

    await waitFor(() => expect(apiClients.kvAdmin.deleteKVStore).toHaveBeenCalledWith(target));
  });
});
