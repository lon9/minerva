import { create } from "@bufbuild/protobuf";
import { Enablement, RegisteredServiceSchema, ServiceDependency_Kind } from "@minerva/api-client";
import { useAuth } from "@minerva/auth";
import { screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { buildOperatorApiClients } from "../../lib/operator-api-clients";
import { renderFeature as renderInShell } from "../../test/render-feature";
import ServiceGraphFeature from "./index";

vi.mock("@minerva/auth", () => ({ useAuth: vi.fn() }));
vi.mock("../../lib/operator-api-clients", () => ({ buildOperatorApiClients: vi.fn() }));

// The canvas itself is covered in components/dag; here only what this screen
// hands it matters.
const canvasProps = vi.fn();
vi.mock("../../components/dag/dag-canvas", () => ({
  DagCanvas: (props: any) => {
    canvasProps(props);
    return (
      <ul>
        {props.nodes.map((n: any) => (
          <li key={n.id}>{`${n.title} | ${n.subtitle}`}</li>
        ))}
      </ul>
    );
  },
}));

const SERVICES = [
  create(RegisteredServiceSchema, {
    serviceName: "iam",
    lifecycle: { enablement: Enablement.ALWAYS_ON, handlesProjectDeletion: true },
  }),
  create(RegisteredServiceSchema, {
    serviceName: "registry",
    lifecycle: {
      enablement: Enablement.OPT_IN,
      handlesProjectDeletion: true,
      dependsOn: [{ serviceName: "iam", kind: ServiceDependency_Kind.HARD }],
    },
  }),
  create(RegisteredServiceSchema, {
    serviceName: "storage",
    lifecycle: {
      enablement: Enablement.OPT_IN,
      handlesProjectDeletion: true,
      dependsOn: [{ serviceName: "registry", kind: ServiceDependency_Kind.SOFT }],
    },
  }),
];

interface Clients {
  listRegisteredServices?: ReturnType<typeof vi.fn>;
}

function renderFeature(clients: Clients = {}) {
  vi.mocked(useAuth).mockReturnValue({} as any);
  vi.mocked(buildOperatorApiClients).mockReturnValue({
    iamPlatformAdmin: {
      listRegisteredServices: clients.listRegisteredServices ?? vi.fn().mockResolvedValue({ services: SERVICES }),
    },
  } as any);
  return renderInShell(<ServiceGraphFeature />);
}

const lastProps = () => canvasProps.mock.calls[canvasProps.mock.calls.length - 1][0];

describe("ServiceGraphFeature", () => {
  beforeEach(() => {
    canvasProps.mockReset();
    vi.mocked(useAuth).mockReset();
    vi.mocked(buildOperatorApiClients).mockReset();
  });

  it("draws every registered service with its enablement and deletion stage", async () => {
    renderFeature();

    expect(await screen.findByText("iam | Always on · Stage 3")).toBeTruthy();
    expect(screen.getByText("registry | Opt-in · Stage 2")).toBeTruthy();
    expect(screen.getByText("storage | Opt-in · Stage 1")).toBeTruthy();
  });

  it("folds the edges into IAM by default and shows them when toggled off", async () => {
    renderFeature();
    await screen.findByText("iam | Always on · Stage 3");
    expect(lastProps().edges.map((e: any) => e.id)).toEqual(["storage->registry"]);

    await userEvent.click(screen.getByLabelText("Fold edges into IAM"));

    await waitFor(() =>
      expect(
        lastProps()
          .edges.map((e: any) => e.id)
          .sort(),
      ).toEqual(["registry->iam", "storage->registry"]),
    );
  });

  it("passes SOFT edges as dashed", async () => {
    renderFeature();
    await screen.findByText("iam | Always on · Stage 3");

    expect(lastProps().edges).toEqual([
      { id: "storage->registry", source: "storage", target: "registry", dashed: true },
    ]);
  });

  it("has no Project selector: the graph is about services, not a Project's enablement", async () => {
    renderFeature();
    await screen.findByText(/^iam \|/);

    expect(screen.queryByRole("combobox", { name: "Project" })).toBeNull();
  });

  it("shows a retryable error when the registered services cannot be loaded", async () => {
    const listRegisteredServices = vi
      .fn()
      .mockRejectedValueOnce(new Error("permission denied"))
      .mockResolvedValue({ services: SERVICES });
    renderFeature({ listRegisteredServices });

    expect(await screen.findByText("Could not load the service graph")).toBeTruthy();
    await userEvent.click(screen.getByRole("button", { name: "Retry" }));

    expect(await screen.findByText("iam | Always on · Stage 3")).toBeTruthy();
  });

  it("titles the page and explains how to read the graph", async () => {
    renderFeature();

    expect(await screen.findByRole("heading", { name: "Service Graph" })).toBeTruthy();
    expect(screen.getByText(/dashed arrows are SOFT dependencies/)).toBeTruthy();
  });

  it("explains that no services are registered yet", async () => {
    renderFeature({ listRegisteredServices: vi.fn().mockResolvedValue({ services: [] }) });

    await waitFor(() => expect(lastProps().emptyMessage).toContain("No services are registered"));
  });
});
