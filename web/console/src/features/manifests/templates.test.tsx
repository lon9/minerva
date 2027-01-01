import { type ApiClients, ParameterType, PlanAction, TemplateScope } from "@minerva/api-client";
import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it, vi } from "vitest";
import { renderFeature } from "../../test/render-feature";
import { ManifestApply } from "./manifest-apply";

const template = { templateId: "tpl-1", name: "web-db", description: "a web app", latestVersion: 2 };
const parameters = [
  { name: "app", type: ParameterType.STRING, description: "name of the app", defaultValue: undefined },
  { name: "replicas", type: ParameterType.INTEGER, description: "", defaultValue: "1" },
];

const plan = {
  planHash: "v1:tpl",
  entries: [
    {
      kind: "Secret",
      name: "token",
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
  missingSecrets: [{ name: "token", version: 1, exists: false, nextVersion: 1, declared: true, description: "" }],
  hasChanges: true,
  expandedManifest: "kind: Secret # expanded",
};

async function* finished() {
  yield { event: { case: "finished", value: { converged: true, message: "" } } };
}

function setup(templates: object[] = [template]) {
  const manifest = {
    planManifest: vi.fn().mockResolvedValue(plan),
    applyManifest: vi.fn().mockImplementation(finished),
    listTemplates: vi.fn().mockResolvedValue({ templates, nextPageToken: "" }),
    getTemplate: vi.fn().mockResolvedValue({ template, version: { version: 2, parameters, manifest: "kind: Secret" } }),
    createTemplate: vi.fn().mockResolvedValue(template),
    deleteTemplate: vi.fn().mockResolvedValue({}),
    publishTemplate: vi.fn().mockResolvedValue(template),
    unpublishTemplate: vi.fn().mockResolvedValue({}),
  };
  const createSecret = vi.fn().mockResolvedValue({ secretId: "s1" });
  const clients = {
    manifest,
    secretAdmin: { createSecret, addSecretVersion: vi.fn().mockResolvedValue({ version: 1 }) },
    projectAdmin: { listEnvironments: vi.fn().mockResolvedValue({ environments: [] }) },
  } as unknown as ApiClients;
  renderFeature(
    <ManifestApply apiClients={clients} projectId="project-1" refreshSession={vi.fn().mockResolvedValue(undefined)} />,
  );
  return { manifest, createSecret };
}

const useTemplate = async () => await userEvent.click(await screen.findByRole("button", { name: "Use web-db" }));

describe("manifest templates", () => {
  it("applies a template with its parameters, showing what it expands to", async () => {
    const { manifest, createSecret } = setup();
    await useTemplate();
    await userEvent.type(await screen.findByLabelText("app"), "shop");

    await userEvent.click(screen.getByRole("button", { name: "Review changes" }));

    expect(await screen.findByText("kind: Secret # expanded")).toBeTruthy();
    const source = { templateId: "tpl-1", version: 2, parameters: { app: "shop" } };
    expect(manifest.planManifest.mock.calls[0][0]).toMatchObject({ manifest: "", template: source });

    await userEvent.type(screen.getByLabelText("Value of secret token"), "v");
    await userEvent.click(screen.getByRole("button", { name: "Apply" }));

    await screen.findByText("Applied.");
    expect(manifest.applyManifest.mock.calls[0][0]).toMatchObject({ template: source, planHash: "v1:tpl" });
    expect(createSecret.mock.calls[0][0].labels).toEqual({ "paas.dev/managed-by": "template-tpl-1" });
  });

  it("locks the inputs while a review is running, so the plan shown is of what is on screen", async () => {
    const { manifest } = setup();
    manifest.planManifest.mockReturnValue(new Promise(() => {}));
    await userEvent.type(screen.getByRole("textbox", { name: "Manifest" }), "kind: Topic");
    await screen.findByRole("button", { name: "Use web-db" });

    await userEvent.click(screen.getByRole("button", { name: "Review changes" }));

    expect(screen.getByRole("textbox", { name: "Manifest" })).toHaveProperty("disabled", true);
    expect(screen.getByRole("combobox")).toHaveProperty("disabled", true);
    expect(screen.getByRole("button", { name: "Use web-db" })).toHaveProperty("disabled", true);
    expect(screen.getByRole("button", { name: "Delete web-db" })).toHaveProperty("disabled", true);
  });

  it("goes back to writing a manifest", async () => {
    setup();
    await useTemplate();
    expect(screen.queryByRole("textbox", { name: "Manifest" })).toBeNull();

    await userEvent.click(await screen.findByRole("button", { name: "Write a manifest instead" }));

    expect(screen.getByRole("textbox", { name: "Manifest" })).toBeTruthy();
  });

  it("saves the written manifest as a template with its parameters", async () => {
    const { manifest } = setup();
    await userEvent.type(screen.getByRole("textbox", { name: "Manifest" }), "kind: Topic");
    await userEvent.click(screen.getByRole("button", { name: "Save as template" }));
    await userEvent.type(screen.getByLabelText("Template name"), "events");
    await userEvent.click(screen.getByRole("button", { name: "Add parameter" }));
    await userEvent.type(screen.getByLabelText("Parameter name"), "app");

    await userEvent.click(screen.getByRole("button", { name: "Save" }));

    await waitFor(() => expect(manifest.createTemplate).toHaveBeenCalled());
    expect(manifest.createTemplate.mock.calls[0][0]).toEqual({
      projectId: "project-1",
      name: "events",
      description: "",
      manifest: "kind: Topic",
      parameters: [{ name: "app", type: ParameterType.STRING }],
    });
  });

  it("deletes a template only after confirming", async () => {
    const { manifest } = setup();
    await userEvent.click(await screen.findByRole("button", { name: "Delete web-db" }));
    expect(manifest.deleteTemplate).not.toHaveBeenCalled();

    await userEvent.click(within(screen.getByRole("alertdialog")).getByRole("button", { name: "Delete" }));

    await waitFor(() =>
      expect(manifest.deleteTemplate.mock.calls[0][0]).toEqual({ projectId: "project-1", templateId: "tpl-1" }),
    );
  });

  it("shows what becomes readable before publishing the latest version", async () => {
    const { manifest } = setup([{ ...template, scope: TemplateScope.PROJECT, publishedVersion: 1 }]);
    expect(await screen.findByText("version 1 published to the organization")).toBeTruthy();

    await userEvent.click(screen.getByRole("button", { name: "Publish web-db" }));

    const dialog = screen.getByRole("alertdialog");
    expect(await within(dialog).findByText("kind: Secret")).toBeTruthy();
    expect(within(dialog).getByText("replicas = 1")).toBeTruthy();
    expect(manifest.publishTemplate).not.toHaveBeenCalled();
    await userEvent.click(within(dialog).getByRole("button", { name: "Publish" }));

    await waitFor(() =>
      expect(manifest.publishTemplate.mock.calls[0][0]).toEqual({
        projectId: "project-1",
        templateId: "tpl-1",
        version: 2,
      }),
    );
  });

  it("offers only what can be done with another project's and a common template", async () => {
    const { manifest } = setup([
      { ...template, scope: TemplateScope.ORGANIZATION, projectId: "owner-project", publishedVersion: 2 },
      { ...template, templateId: "tpl-2", name: "base", scope: TemplateScope.COMMON, projectId: "" },
    ]);

    expect(await screen.findByText("Organization")).toBeTruthy();
    expect(screen.getByText("Common")).toBeTruthy();
    for (const name of ["web-db", "base"]) {
      expect(screen.queryByRole("button", { name: `Delete ${name}` })).toBeNull();
      expect(screen.queryByRole("button", { name: `Publish ${name}` })).toBeNull();
    }
    expect(screen.queryByRole("button", { name: "Withdraw base" })).toBeNull();

    await userEvent.click(screen.getByRole("button", { name: "Withdraw web-db" }));
    await userEvent.click(within(screen.getByRole("alertdialog")).getByRole("button", { name: "Withdraw" }));

    await waitFor(() =>
      expect(manifest.unpublishTemplate.mock.calls[0][0]).toEqual({ projectId: "owner-project", templateId: "tpl-1" }),
    );
  });

  it("shows a description line by line in the list and while the template is used", async () => {
    const description = "Needs a GitHub token.\nUse a dedicated Project.";
    setup([{ ...template, description }]);
    const shown = () => screen.getAllByText((_, el) => el?.textContent === description);
    await screen.findByRole("button", { name: "Use web-db" });
    expect(shown()).toHaveLength(1);
    expect(shown()[0].className).toContain("whitespace-pre-wrap");

    await useTemplate();
    await screen.findByLabelText("app");

    expect(shown()).toHaveLength(2);
    expect(shown()[1].className).toContain("whitespace-pre-wrap");
  });

  it("saves a description of several lines", async () => {
    const { manifest } = setup();
    await userEvent.type(screen.getByRole("textbox", { name: "Manifest" }), "kind: Topic");
    await userEvent.click(screen.getByRole("button", { name: "Save as template" }));
    await userEvent.type(screen.getByLabelText("Template name"), "events");
    await userEvent.type(screen.getByLabelText("Description"), "first{enter}second");

    await userEvent.click(screen.getByRole("button", { name: "Save" }));

    await waitFor(() => expect(manifest.createTemplate).toHaveBeenCalled());
    expect(manifest.createTemplate.mock.calls[0][0]).toMatchObject({ description: "first\nsecond" });
  });
});
