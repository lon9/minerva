import { create } from "@bufbuild/protobuf";
import { Enablement, RegisteredServiceSchema, ServiceDependency_Kind } from "@minerva/api-client";
import { describe, expect, it } from "vitest";
import { buildServiceGraph, IAM_SERVICE_NAME } from "./model";

interface ServiceInit {
  name: string;
  enablement?: Enablement;
  dependsOn?: [string, ServiceDependency_Kind][];
  handlesProjectDeletion?: boolean;
}

function service({ name, enablement = Enablement.OPT_IN, dependsOn = [], handlesProjectDeletion = true }: ServiceInit) {
  return create(RegisteredServiceSchema, {
    serviceName: name,
    lifecycle: {
      enablement,
      dependsOn: dependsOn.map(([serviceName, kind]) => ({ serviceName, kind })),
      handlesProjectDeletion,
    },
  });
}

const HARD = ServiceDependency_Kind.HARD;
const SOFT = ServiceDependency_Kind.SOFT;

// application -> registry -> iam (all HARD), application ~> storage (SOFT), storage -> iam
const SERVICES = [
  service({ name: IAM_SERVICE_NAME, enablement: Enablement.ALWAYS_ON }),
  service({ name: "registry", dependsOn: [[IAM_SERVICE_NAME, HARD]] }),
  service({ name: "storage", dependsOn: [[IAM_SERVICE_NAME, HARD]] }),
  service({
    name: "application",
    dependsOn: [
      ["registry", HARD],
      ["storage", SOFT],
      [IAM_SERVICE_NAME, HARD],
    ],
  }),
];

const nodeById = (graph: ReturnType<typeof buildServiceGraph>, id: string) => graph.nodes.find((n) => n.id === id)!;
const options = { collapseIamEdges: false };

describe("buildServiceGraph", () => {
  it("returns an empty graph for no services", () => {
    expect(buildServiceGraph([], options)).toEqual({ nodes: [], edges: [] });
  });

  it("makes one node per registered service, telling ALWAYS_ON and OPT_IN apart", () => {
    const graph = buildServiceGraph(SERVICES, options);

    expect(graph.nodes.map((n) => n.id).sort()).toEqual(["application", "iam", "registry", "storage"]);
    expect(nodeById(graph, "iam").subtitle).toContain("Always on");
    expect(nodeById(graph, "registry").subtitle).toContain("Opt-in");
    expect(nodeById(graph, "iam").className).not.toBe(nodeById(graph, "registry").className);
  });

  it("draws HARD dependencies solid and SOFT ones dashed, dependent -> dependency", () => {
    const graph = buildServiceGraph(SERVICES, options);

    expect(graph.edges).toContainEqual({
      id: "application->registry",
      source: "application",
      target: "registry",
      dashed: false,
    });
    expect(graph.edges).toContainEqual({
      id: "application->storage",
      source: "application",
      target: "storage",
      dashed: true,
    });
  });

  it("shows an unregistered dependency target as a placeholder node", () => {
    const graph = buildServiceGraph([service({ name: "build", dependsOn: [["ghost", HARD]] })], options);

    expect(nodeById(graph, "ghost")).toMatchObject({ registered: false, subtitle: "Not registered" });
    expect(nodeById(graph, "build").registered).toBe(true);
  });

  it("leaves out registered rows that declare no lifecycle, since they have no dependencies to show", () => {
    const credentialOnly = create(RegisteredServiceSchema, { serviceName: "registry-kubelet-default" });
    const graph = buildServiceGraph([...SERVICES, credentialOnly], { collapseIamEdges: false });

    expect(graph.nodes.map((n) => n.id)).not.toContain("registry-kubelet-default");
    expect(graph.nodes.map((n) => n.id)).toContain("registry");
  });

  it("collapses edges into IAM, and adds no placeholder node for a hidden edge target", () => {
    const withoutIam = SERVICES.filter((s) => s.serviceName !== IAM_SERVICE_NAME);

    const collapsed = buildServiceGraph(withoutIam, { ...options, collapseIamEdges: true });
    const expanded = buildServiceGraph(withoutIam, options);

    expect(collapsed.edges.some((e) => e.target === IAM_SERVICE_NAME)).toBe(false);
    expect(collapsed.edges.some((e) => e.id === "application->registry")).toBe(true);
    expect(collapsed.nodes.some((n) => n.id === IAM_SERVICE_NAME)).toBe(false);
    expect(expanded.edges.filter((e) => e.target === IAM_SERVICE_NAME)).toHaveLength(3);
    expect(expanded.nodes.some((n) => n.id === IAM_SERVICE_NAME)).toBe(true);
  });

  describe("deletion stages", () => {
    it("numbers stages dependents-first with IAM last (0-based)", () => {
      const graph = buildServiceGraph(SERVICES, options);

      expect(nodeById(graph, "application").stage).toBe(0);
      expect(nodeById(graph, "registry").stage).toBe(1);
      expect(nodeById(graph, "storage").stage).toBe(1);
      expect(nodeById(graph, IAM_SERVICE_NAME).stage).toBe(2);
    });

    it("gives no stage to a service that does not handle Project deletion, and ignores its edges", () => {
      const graph = buildServiceGraph(
        [
          service({ name: "docs", handlesProjectDeletion: false, dependsOn: [["registry", HARD]] }),
          service({ name: "registry" }),
        ],
        options,
      );

      expect(nodeById(graph, "docs").stage).toBeNull();
      expect(nodeById(graph, "registry").stage).toBe(0);
    });

    it("keeps stage numbers when IAM edges are only collapsed from view", () => {
      const graph = buildServiceGraph(SERVICES, { ...options, collapseIamEdges: true });

      expect(nodeById(graph, IAM_SERVICE_NAME).stage).toBe(2);
    });

    it("gives no stage to services caught in a cycle instead of looping", () => {
      const graph = buildServiceGraph(
        [service({ name: "a", dependsOn: [["b", HARD]] }), service({ name: "b", dependsOn: [["a", HARD]] })],
        options,
      );

      expect(nodeById(graph, "a").stage).toBeNull();
      expect(nodeById(graph, "b").stage).toBeNull();
    });
  });
});
