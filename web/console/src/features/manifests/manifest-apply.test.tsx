import { type ApiClients, ApplyStatus, PlanAction, ResourcePhase } from "@minerva/api-client";
import { screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it, vi } from "vitest";
import { renderFeature } from "../../test/render-feature";
import { ENABLE_POLL_MS } from "../services/enable-service";
import { ManifestApply } from "./manifest-apply";

const yaml = "apiVersion: minerva.dev/v1\nkind: Topic\nmetadata: {name: orders}\nspec: {}\n";

const plan = (over: object = {}) => ({
  planHash: "v1:abc",
  entries: [
    {
      kind: "Topic",
      name: "orders",
      environment: "",
      action: PlanAction.CREATE,
      changedPaths: [],
      immutablePaths: [],
      releaseFrom: "",
      releaseTo: "",
      warnings: [],
    },
  ],
  disabledServices: [] as string[],
  missingSecrets: [] as object[],
  hasChanges: true,
  ...over,
});

async function* stream(...events: object[]) {
  for (const event of events) yield event;
}

const done = (converged: boolean, message = "") => ({
  event: { case: "finished", value: { converged, message } },
});
const result = (name: string, status: ApplyStatus, message = "") => ({
  event: { case: "result", value: { kind: "Topic", name, environment: "", status, message } },
});

function setup(
  over: Partial<
    Record<
      "planManifest" | "applyManifest" | "createSecret" | "addSecretVersion" | "listSecrets" | "enableService",
      unknown
    >
  > = {},
) {
  const calls: string[] = [];
  const planManifest = vi.fn().mockResolvedValue(plan());
  const applyManifest = vi.fn().mockImplementation(() => {
    calls.push("apply");
    return stream(result("orders", ApplyStatus.CREATED), done(true));
  });
  const createSecret = vi.fn().mockImplementation(async () => {
    calls.push("createSecret");
    return { secretId: "s1" };
  });
  const addSecretVersion = vi.fn().mockImplementation(async () => {
    calls.push("addSecretVersion");
    return { version: 1 };
  });
  const listSecrets = vi.fn().mockResolvedValue({ secrets: [{ secretId: "s-existing", name: "token" }] });
  const enableService = vi.fn().mockResolvedValue({});
  const fns = { planManifest, applyManifest, createSecret, addSecretVersion, listSecrets, enableService, ...over };
  const clients = {
    manifest: {
      planManifest: fns.planManifest,
      applyManifest: fns.applyManifest,
      listTemplates: vi.fn().mockResolvedValue({ templates: [], nextPageToken: "" }),
    },
    secretAdmin: {
      createSecret: fns.createSecret,
      addSecretVersion: fns.addSecretVersion,
      listSecrets: fns.listSecrets,
    },
    projectAdmin: {
      enableService: fns.enableService,
      listEnabledServices: vi.fn().mockResolvedValue({
        enabledServices: [{ serviceName: "pubsub", status: { phase: ResourcePhase.AVAILABLE } }],
      }),
      listEnvironments: vi.fn().mockResolvedValue({ environments: [] }),
    },
  } as unknown as ApiClients;
  const refreshSession = vi.fn().mockImplementation(async () => {
    calls.push("refresh");
  });
  renderFeature(
    <ManifestApply apiClients={clients} projectId="project-1" refreshSession={refreshSession} initialManifest={yaml} />,
  );
  return { fns: fns as typeof fns & Record<string, ReturnType<typeof vi.fn>>, calls, refreshSession };
}

const planButton = () => screen.getByRole("button", { name: "Review changes" });
const applyButton = () => screen.queryByRole("button", { name: "Apply" });

describe("ManifestApply", () => {
  // ADR-0180 relies on this: the access a manifest gives is read before applying.
  it("shows the access being given before the Apply button, also on unchanged resources", async () => {
    const entry = (kind: string, action: PlanAction, warnings: string[]) => ({
      ...plan().entries[0],
      kind,
      name: "app",
      action,
      warnings,
    });
    const grant = 'it holds Role "tasks": project.tasks.create';
    const held = "already holds Roles this manifest does not give it: admin";
    setup({
      planManifest: vi.fn().mockResolvedValue(
        plan({
          entries: [
            entry("ServiceAccount", PlanAction.UNCHANGED, [held]),
            entry("WorkloadIdentityBinding", PlanAction.CREATE, [grant]),
          ],
        }),
      ),
    });

    await userEvent.click(planButton());

    const apply = await screen.findByRole("button", { name: "Apply" });
    for (const text of [held, grant]) {
      const line = screen.getByText(text);
      expect(line.compareDocumentPosition(apply) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    }
  });

  it("applies only after the changes were reviewed, with the reviewed hash and a fresh token", async () => {
    const { fns, calls } = setup();
    expect(applyButton()).toBeNull();

    await userEvent.click(planButton());
    expect(await screen.findByText("Create")).toBeTruthy();
    await userEvent.click(screen.getByRole("button", { name: "Apply" }));

    expect(await screen.findByText("Applied.")).toBeTruthy();
    expect(calls).toEqual(["refresh", "apply"]);
    expect(fns.applyManifest.mock.calls[0][0]).toMatchObject({
      projectId: "project-1",
      manifest: yaml,
      planHash: "v1:abc",
    });
    expect(screen.getByText("Created")).toBeTruthy();
  });

  it("drops the review when the manifest is edited", async () => {
    setup();
    await userEvent.click(planButton());
    await screen.findByText("Create");

    await userEvent.type(screen.getByRole("textbox", { name: "Manifest" }), "# changed");

    expect(applyButton()).toBeNull();
  });

  it("offers to enable missing services and reviews again once the enablement has taken effect", async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    try {
      const planManifest = vi
        .fn()
        .mockResolvedValueOnce(plan({ disabledServices: ["pubsub"] }))
        .mockResolvedValue(plan());
      const { fns } = setup({ planManifest });
      const user = userEvent.setup({ advanceTimers: vi.advanceTimersByTime });

      await user.click(planButton());
      expect(await screen.findByRole("button", { name: "Enable pubsub" })).toBeTruthy();
      expect((screen.getByRole("button", { name: "Apply" }) as HTMLButtonElement).disabled).toBe(true);
      await user.click(screen.getByRole("button", { name: "Enable pubsub" }));

      expect(await screen.findByText(/waiting for the service/i)).toBeTruthy();
      expect((planButton() as HTMLButtonElement).disabled).toBe(true);
      expect((screen.getByRole("textbox", { name: "Manifest" }) as HTMLTextAreaElement).disabled).toBe(true);
      expect(planManifest).toHaveBeenCalledTimes(1);
      await vi.advanceTimersByTimeAsync(ENABLE_POLL_MS);

      await waitFor(() => expect(planManifest).toHaveBeenCalledTimes(2));
      expect(screen.queryByText(/waiting for the service/i)).toBeNull();
      expect(fns.enableService.mock.calls[0][0]).toEqual({ projectId: "project-1", serviceName: "pubsub" });
    } finally {
      vi.useRealTimers();
    }
  });

  it("creates a missing secret and its value before applying, without sending the value to apply", async () => {
    const planManifest = vi.fn().mockResolvedValue(
      plan({
        missingSecrets: [
          { name: "token", version: 1, exists: false, nextVersion: 1, declared: true, description: "api token" },
        ],
      }),
    );
    const { fns, calls } = setup({ planManifest });
    await userEvent.click(planButton());
    const apply = () => screen.getByRole("button", { name: "Apply" }) as HTMLButtonElement;
    await screen.findByText("Create");
    expect(apply().disabled).toBe(true);

    await userEvent.type(screen.getByLabelText("Value of secret token"), "s3cret");
    await userEvent.click(apply());

    await screen.findByText("Applied.");
    expect(calls).toEqual(["refresh", "createSecret", "addSecretVersion", "apply"]);
    expect(fns.createSecret.mock.calls[0][0]).toEqual({
      projectId: "project-1",
      name: "token",
      description: "api token",
      labels: { "paas.dev/managed-by": "console" },
    });
    expect(new TextDecoder().decode(fns.addSecretVersion.mock.calls[0][0].data)).toBe("s3cret");
    expect(JSON.stringify(fns.applyManifest.mock.calls[0][0])).not.toContain("s3cret");
  });

  it("adds the value to a secret that already exists", async () => {
    const planManifest = vi.fn().mockResolvedValue(
      plan({
        missingSecrets: [{ name: "token", version: 2, exists: true, nextVersion: 2, declared: false, description: "" }],
      }),
    );
    const addSecretVersion = vi.fn().mockResolvedValue({ version: 2 });
    const { fns } = setup({ planManifest, addSecretVersion });
    await userEvent.click(planButton());
    await userEvent.type(await screen.findByLabelText("Value of secret token"), "v2");

    await userEvent.click(screen.getByRole("button", { name: "Apply" }));

    await screen.findByText("Applied.");
    expect(fns.createSecret).not.toHaveBeenCalled();
    expect(fns.addSecretVersion.mock.calls[0][0]).toMatchObject({ secretId: "s-existing" });
  });

  it("does not apply when another value took the referenced version first", async () => {
    const planManifest = vi.fn().mockResolvedValue(
      plan({
        missingSecrets: [{ name: "token", version: 2, exists: true, nextVersion: 2, declared: false, description: "" }],
      }),
    );
    const addSecretVersion = vi.fn().mockResolvedValue({ version: 3 });
    const { fns } = setup({ planManifest, addSecretVersion });
    await userEvent.click(planButton());
    await userEvent.type(await screen.findByLabelText("Value of secret token"), "v2");

    await userEvent.click(screen.getByRole("button", { name: "Apply" }));

    expect(await screen.findByText(/became version 3/)).toBeTruthy();
    expect(fns.applyManifest).not.toHaveBeenCalled();
  });

  it("cannot apply when adding a value would not create the referenced version", async () => {
    const planManifest = vi.fn().mockResolvedValue(
      plan({
        missingSecrets: [{ name: "token", version: 3, exists: true, nextVersion: 2, declared: false, description: "" }],
      }),
    );
    setup({ planManifest });

    await userEvent.click(planButton());

    expect(await screen.findByText(/version 3 of secret token/)).toBeTruthy();
    expect(screen.queryByLabelText("Value of secret token")).toBeNull();
    expect((screen.getByRole("button", { name: "Apply" }) as HTMLButtonElement).disabled).toBe(true);
  });

  it("cannot apply a plan that would replace a resource or changes nothing", async () => {
    const replace = { ...plan().entries[0], action: PlanAction.REPLACE, immutablePaths: ["kind"] };
    const planManifest = vi
      .fn()
      .mockResolvedValueOnce(plan({ entries: [replace] }))
      .mockResolvedValue(plan({ hasChanges: false }));
    setup({ planManifest });

    await userEvent.click(planButton());
    expect(await screen.findByText(/deleted and recreated/)).toBeTruthy();
    expect((screen.getByRole("button", { name: "Apply" }) as HTMLButtonElement).disabled).toBe(true);

    await userEvent.click(planButton());
    expect(await screen.findByText("Nothing to change.")).toBeTruthy();
  });

  it("clears the last run's outcome once the manifest is edited", async () => {
    const applyManifest = vi.fn().mockImplementation(() => stream(done(false, "the plan changed")));
    setup({ applyManifest });
    await userEvent.click(planButton());
    await userEvent.click(await screen.findByRole("button", { name: "Apply" }));
    expect(await screen.findByText("the plan changed")).toBeTruthy();

    await userEvent.type(screen.getByRole("textbox", { name: "Manifest" }), "# changed");

    expect(screen.queryByText("the plan changed")).toBeNull();
  });

  it("asks for another review when not everything was applied", async () => {
    const applyManifest = vi
      .fn()
      .mockImplementation(() =>
        stream(result("orders", ApplyStatus.FAILED, "quota exceeded"), done(false, "not everything was applied")),
      );
    setup({ applyManifest });
    await userEvent.click(planButton());

    await userEvent.click(await screen.findByRole("button", { name: "Apply" }));

    // The server's message has no final stop, so it stands apart from ours.
    expect(await screen.findByText("quota exceeded")).toBeTruthy();
    expect(screen.getByText("Review the changes again to see what is left.")).toBeTruthy();
    expect(applyButton()).toBeNull();
  });

  it("asks for another review when the stream is cut", async () => {
    async function* cut() {
      yield result("orders", ApplyStatus.CREATED);
      throw new Error("connection lost");
    }
    setup({ applyManifest: vi.fn().mockImplementation(() => cut()) });
    await userEvent.click(planButton());

    await userEvent.click(await screen.findByRole("button", { name: "Apply" }));

    expect(await screen.findByRole("alert")).toBeTruthy();
    expect(screen.getByText("Created")).toBeTruthy();
    expect(applyButton()).toBeNull();
  });
});
