import { Enablement, type RegisteredService, ServiceDependency_Kind } from "@minerva/api-client";

// Every service HARD-depends on IAM (ADR-0075 Decision 5), so IAM's incoming
// edges bury the rest of the graph; the screen can fold them away.
export const IAM_SERVICE_NAME = "iam";

const ALWAYS_ON_CLASS = "bg-info-muted text-info border-info/40";
const OPT_IN_CLASS = "bg-success-muted text-success border-success/40";
const UNREGISTERED_CLASS = "bg-muted text-muted-foreground border-border border-dashed";

export interface ServiceGraphNode {
  id: string;
  title: string;
  subtitle: string;
  className: string;
  registered: boolean;
  /** 0-based Project deletion stage (dependents first); null when the service takes no part in the cascade. */
  stage: number | null;
}

export interface ServiceGraphEdge {
  id: string;
  source: string;
  target: string;
  dashed: boolean;
}

export interface ServiceGraph {
  nodes: ServiceGraphNode[];
  edges: ServiceGraphEdge[];
}

export interface ServiceGraphOptions {
  collapseIamEdges: boolean;
}

interface Dependency {
  from: string;
  to: string;
  kind: ServiceDependency_Kind;
}

function collectDependencies(services: RegisteredService[]): Dependency[] {
  return services.flatMap((service) =>
    (service.lifecycle?.dependsOn ?? []).map((dependency) => ({
      from: service.serviceName,
      to: dependency.serviceName,
      kind: dependency.kind,
    })),
  );
}

/**
 * Deletion stages the way the Project Service's cascade computes them
 * (svcgraph.DeletionStages): dependents before their dependencies, only edges
 * with both ends taking part count. A cycle (which registration rejects, so
 * only a stale read could show one) leaves its members without a stage.
 */
function computeStages(participants: ReadonlySet<string>, dependencies: Dependency[]): Map<string, number> {
  const remainingDependents = new Map<string, number>([...participants].map((name) => [name, 0]));
  const active = dependencies.filter((d) => participants.has(d.from) && participants.has(d.to));
  for (const dependency of active) {
    remainingDependents.set(dependency.to, (remainingDependents.get(dependency.to) ?? 0) + 1);
  }

  const stages = new Map<string, number>();
  for (let stage = 0; remainingDependents.size > 0; stage++) {
    const ready = [...remainingDependents].filter(([, count]) => count === 0).map(([name]) => name);
    if (ready.length === 0) break;
    for (const name of ready) {
      remainingDependents.delete(name);
      stages.set(name, stage);
    }
    for (const dependency of active) {
      if (ready.includes(dependency.from) && remainingDependents.has(dependency.to)) {
        remainingDependents.set(dependency.to, (remainingDependents.get(dependency.to) as number) - 1);
      }
    }
  }
  return stages;
}

function describeNode(
  service: RegisteredService,
  stage: number | null,
): Pick<ServiceGraphNode, "subtitle" | "className"> {
  const alwaysOn = service.lifecycle?.enablement === Enablement.ALWAYS_ON;
  const parts = [alwaysOn ? "Always on" : "Opt-in"];
  if (stage !== null) parts.push(`Stage ${stage + 1}`);
  const base = alwaysOn ? ALWAYS_ON_CLASS : OPT_IN_CLASS;
  return { subtitle: parts.join(" · "), className: base };
}

/**
 * Builds the Operator's service dependency graph from ListRegisteredServices:
 * one node per registered service (plus a placeholder for each unregistered
 * dependency target, which registration allows), one edge per declared
 * dependency (dependent -> dependency; SOFT dashed). Every service that
 * handles Project deletion is given its deletion stage.
 */
export function buildServiceGraph(allServices: RegisteredService[], options: ServiceGraphOptions): ServiceGraph {
  // A row without a lifecycle (a kubelet pull credential, a service that only
  // authenticates) declares no dependencies, so it has nothing to place here.
  const services = allServices.filter((service) => service.lifecycle !== undefined);
  const dependencies = collectDependencies(services);
  const registered = new Set(services.map((service) => service.serviceName));

  const participants = new Set(
    services.filter((service) => service.lifecycle?.handlesProjectDeletion).map((service) => service.serviceName),
  );
  const stages = computeStages(participants, dependencies);

  const visibleDependencies = dependencies.filter(
    (dependency) => !(options.collapseIamEdges && dependency.to === IAM_SERVICE_NAME),
  );

  const nodes: ServiceGraphNode[] = services.map((service) => {
    const stage = stages.get(service.serviceName) ?? null;
    return {
      id: service.serviceName,
      title: service.serviceName,
      registered: true,
      stage,
      ...describeNode(service, stage),
    };
  });
  const placeholders = new Set(visibleDependencies.map((d) => d.to).filter((name) => !registered.has(name)));
  for (const name of placeholders) {
    nodes.push({
      id: name,
      title: name,
      subtitle: "Not registered",
      className: UNREGISTERED_CLASS,
      registered: false,
      stage: null,
    });
  }

  return {
    nodes,
    edges: visibleDependencies.map((dependency) => ({
      id: `${dependency.from}->${dependency.to}`,
      source: dependency.from,
      target: dependency.to,
      dashed: dependency.kind === ServiceDependency_Kind.SOFT,
    })),
  };
}
