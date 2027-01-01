import { ParameterType } from "@minerva/api-client";
import { useAuth } from "@minerva/auth";
import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it, vi } from "vitest";
import { buildOperatorApiClients } from "../../lib/operator-api-clients";
import { renderFeature as renderInShell } from "../../test/render-feature";
import ManifestTemplatesFeature from "./index";

vi.mock("@minerva/auth", () => ({ useAuth: vi.fn() }));
vi.mock("../../lib/operator-api-clients", () => ({ buildOperatorApiClients: vi.fn() }));

const template = { templateId: "tpl-1", name: "web-db", description: "a web app", latestVersion: 2 };

function renderFeature(templates: object[] = [template]) {
  const api = {
    listCommonTemplates: vi.fn().mockResolvedValue({ templates, nextPageToken: "" }),
    getCommonTemplate: vi.fn().mockResolvedValue({
      template,
      version: {
        version: 2,
        manifest: "kind: Secret",
        parameters: [{ name: "replicas", type: ParameterType.INTEGER, defaultValue: "1", description: "" }],
      },
    }),
    createCommonTemplate: vi.fn().mockResolvedValue(template),
    addCommonTemplateVersion: vi.fn().mockResolvedValue({ version: 3 }),
    deleteCommonTemplate: vi.fn().mockResolvedValue({}),
  };
  vi.mocked(useAuth).mockReturnValue({} as any);
  vi.mocked(buildOperatorApiClients).mockReturnValue({ manifestPlatform: api } as any);
  renderInShell(<ManifestTemplatesFeature />);
  return api;
}

const confirm = async (button: string) =>
  await userEvent.click(within(screen.getByRole("alertdialog")).getByRole("button", { name: button }));

describe("ManifestTemplatesFeature", () => {
  it("registers a template with its parameters after confirming", async () => {
    const api = renderFeature();
    await userEvent.type(screen.getByLabelText("Name"), "events");
    await userEvent.type(screen.getByLabelText("Manifest"), "kind: Topic");
    await userEvent.type(screen.getByLabelText(/^Parameters/), "app{enter}port:integer=8080");

    await userEvent.click(screen.getByRole("button", { name: "Register" }));
    expect(api.createCommonTemplate).not.toHaveBeenCalled();
    await confirm("Register");

    await waitFor(() => expect(api.createCommonTemplate).toHaveBeenCalled());
    expect(api.createCommonTemplate.mock.calls[0][0]).toEqual({
      name: "events",
      description: "",
      manifest: "kind: Topic",
      parameters: [
        { name: "app", type: ParameterType.STRING },
        { name: "port", type: ParameterType.INTEGER, defaultValue: "8080" },
      ],
    });
  });

  it("refuses a parameter of an unknown type without sending it", async () => {
    const api = renderFeature();
    await userEvent.type(screen.getByLabelText("Name"), "events");
    await userEvent.type(screen.getByLabelText("Manifest"), "kind: Topic");
    await userEvent.type(screen.getByLabelText(/^Parameters/), "port:number");

    expect(screen.getByText("Line 1: the type is not string, integer or boolean.")).toBeTruthy();
    expect(screen.getByRole("button", { name: "Register" })).toHaveProperty("disabled", true);
    expect(api.createCommonTemplate).not.toHaveBeenCalled();
  });

  it("shows a template and adds a version starting from it", async () => {
    const api = renderFeature();

    await userEvent.click(await screen.findByRole("button", { name: "View web-db" }));

    await waitFor(() => expect((screen.getByLabelText("Manifest") as HTMLTextAreaElement).value).toBe("kind: Secret"));
    expect((screen.getByLabelText(/^Parameters/) as HTMLTextAreaElement).value).toBe("replicas:integer=1");
    await userEvent.click(screen.getByRole("button", { name: "Add version" }));
    await confirm("Add version");

    await waitFor(() => expect(api.addCommonTemplateVersion).toHaveBeenCalled());
    expect(api.addCommonTemplateVersion.mock.calls[0][0]).toMatchObject({
      templateId: "tpl-1",
      manifest: "kind: Secret",
    });
  });

  it("deletes a template only after confirming", async () => {
    const api = renderFeature();
    await userEvent.click(await screen.findByRole("button", { name: "Delete web-db" }));
    expect(api.deleteCommonTemplate).not.toHaveBeenCalled();

    await confirm("Delete");

    await waitFor(() => expect(api.deleteCommonTemplate.mock.calls[0][0]).toEqual({ templateId: "tpl-1" }));
  });

  it("keeps the lines of a description, when registering and in the list", async () => {
    const api = renderFeature([{ ...template, description: "first\nsecond" }]);
    const cell = await screen.findByText((_, el) => el?.textContent === "first\nsecond" && el.tagName === "SPAN");
    expect(cell.className).toContain("whitespace-pre-wrap");

    await userEvent.type(screen.getByLabelText("Name"), "events");
    await userEvent.type(screen.getByLabelText("Description"), "one{enter}two");
    await userEvent.type(screen.getByLabelText("Manifest"), "kind: Topic");
    await userEvent.click(screen.getByRole("button", { name: "Register" }));
    await confirm("Register");

    await waitFor(() => expect(api.createCommonTemplate).toHaveBeenCalled());
    expect(api.createCommonTemplate.mock.calls[0][0]).toMatchObject({ description: "one\ntwo" });
  });
});
