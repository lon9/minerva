import { type ApiClients, ResourcePhase } from "@minerva/api-client";
import { screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it, vi } from "vitest";
import { renderFeature } from "../../test/render-feature";
import { AiDesign } from "./ai-design";

const designed = {
  summary: "A web app with a bucket",
  designNotes: ["Secrets are referenced with secretRefs"],
  manifestYaml: "kind: Bucket\nname: images\n",
  plan: [{ kind: "Bucket", name: "images", action: "create" }],
  unsupported: ["GPU"],
  assumptions: ["PostgreSQL 16"],
  valid: true,
  errors: [] as string[],
};

/** The finished run the RPC answers with. */
const designRun = (value: object) => ({
  status: { phase: ResourcePhase.AVAILABLE },
  result: { case: "design", value },
});

function clientsWith(designArchitecture: ReturnType<typeof vi.fn>): ApiClients {
  return { ai: { designArchitecture } } as unknown as ApiClients;
}

async function submit(requirements: string): Promise<void> {
  await userEvent.type(screen.getByRole("textbox"), requirements);
  await userEvent.click(screen.getByRole("button", { name: "Design" }));
}

describe("AiDesign", () => {
  it("sends the requirements with the project and shows manifest, plan, unsupported and assumptions", async () => {
    const design = vi.fn().mockResolvedValue(designRun(designed));
    renderFeature(<AiDesign apiClients={clientsWith(design)} projectId="project-1" />);

    await submit("a web app with images");

    expect(await screen.findByText(/kind: Bucket/)).toBeTruthy();
    expect(design.mock.calls[0][0]).toEqual({ projectId: "project-1", requirements: "a web app with images" });
    expect(screen.getByText("A web app with a bucket")).toBeTruthy();
    expect(screen.getByText("GPU")).toBeTruthy();
    expect(screen.getByText("PostgreSQL 16")).toBeTruthy();
    expect(screen.getByText(/create/)).toBeTruthy();
  });

  it("offers no apply button, only copying, without the manifest service", async () => {
    renderFeature(
      <AiDesign apiClients={clientsWith(vi.fn().mockResolvedValue(designRun(designed)))} projectId="project-1" />,
    );

    await submit("x");
    await screen.findByText(/kind: Bucket/);

    expect(screen.queryByRole("button", { name: /apply/i })).toBeNull();
    expect(screen.getByRole("button", { name: "Copy" })).toBeTruthy();
  });

  it("takes the manifest to the apply screen where the manifest service is installed", async () => {
    const clients = {
      ai: { designArchitecture: vi.fn().mockResolvedValue(designRun(designed)) },
      projectAdmin: {
        listAvailableServices: vi.fn().mockResolvedValue({ services: [], alwaysOnServices: ["manifest"] }),
      },
    } as unknown as ApiClients;
    renderFeature(<AiDesign apiClients={clients} projectId="project-1" />);

    await submit("x");
    await userEvent.click(await screen.findByRole("button", { name: "Apply this design" }));

    expect(screen.getByTestId("location").textContent).toContain("/o");
  });

  it("shows validation errors and no manifest when the design is invalid", async () => {
    const design = vi
      .fn()
      .mockResolvedValue(designRun({ ...designed, valid: false, errors: ["unknown kind Bad"], plan: [] }));
    renderFeature(<AiDesign apiClients={clientsWith(design)} projectId="project-1" />);

    await submit("x");

    expect(await screen.findByText("unknown kind Bad")).toBeTruthy();
    expect(screen.queryByText(/kind: Bucket/)).toBeNull();
  });

  it("shows the error when the call fails", async () => {
    renderFeature(
      <AiDesign apiClients={clientsWith(vi.fn().mockRejectedValue(new Error("boom")))} projectId="project-1" />,
    );

    await submit("x");

    expect(await screen.findByRole("alert")).toBeTruthy();
  });

  it("does not send blank requirements", async () => {
    const design = vi.fn();
    renderFeature(<AiDesign apiClients={clientsWith(design)} projectId="project-1" />);

    await userEvent.type(screen.getByRole("textbox"), "   ");

    expect((screen.getByRole("button", { name: "Design" }) as HTMLButtonElement).disabled).toBe(true);
    expect(design).not.toHaveBeenCalled();
  });

  it("does not say nothing can be applied here where there is an apply button", async () => {
    const clients = {
      projectAdmin: {
        listAvailableServices: vi.fn().mockResolvedValue({ services: [], alwaysOnServices: ["manifest"] }),
      },
    } as unknown as ApiClients;
    renderFeature(<AiDesign apiClients={clients} projectId="project-1" />);

    expect(await screen.findByText(/apply it from here/i)).toBeTruthy();
    expect(screen.queryByText(/Nothing is applied/)).toBeNull();
  });
});
