import type { ApiClients, ResourcePhase } from "@minerva/api-client";
import { useQueries, useQuery } from "@tanstack/react-query";

const PAGE_SIZE = 200;

export type ResourceKind =
  | "environment"
  | "application"
  | "job"
  | "function"
  | "database"
  | "kv"
  | "workspace"
  | "bucket"
  | "secret"
  | "topic"
  | "subscription"
  | "customDomain"
  | "task";

export interface OwnedResource {
  key: string;
  kind: ResourceKind;
  name: string;
  /** Name of the owned Environment the resource runs in, "" for the rest. */
  environment: string;
  status?: { phase: ResourcePhase; reason?: string };
  /** Set on child Tasks, which have a page of their own. */
  taskId?: string;
}

export interface TaskResources {
  resources: readonly OwnedResource[];
  /** Kinds whose list failed: the table is incomplete for them. */
  failedKinds: readonly ResourceKind[];
  isLoading: boolean;
}

interface Source {
  id: string;
  kind: ResourceKind;
  /** The opt-in service that serves the list (ADR-0100); absent when always served. */
  service?: string;
  load: () => Promise<OwnedResource[]>;
}

async function listAll<T>(
  fetchPage: (page: { pageSize: number; pageToken: string }) => Promise<{ items: T[]; nextPageToken?: string }>,
): Promise<T[]> {
  const all: T[] = [];
  let pageToken = "";
  do {
    const page = await fetchPage({ pageSize: PAGE_SIZE, pageToken });
    all.push(...page.items);
    pageToken = page.nextPageToken ?? "";
  } while (pageToken !== "");
  return all;
}

interface Named {
  name: string;
  status?: OwnedResource["status"];
}

function rows(kind: ResourceKind, items: readonly Named[], environment = ""): OwnedResource[] {
  return items.map((item) => ({
    key: `${kind}/${environment}/${item.name}`,
    kind,
    name: item.name,
    environment,
    status: item.status,
  }));
}

function projectSources(api: ApiClients, projectId: string, taskId: string): Source[] {
  const owned = <T extends { taskId: string }>(items: T[]) => items.filter((item) => item.taskId === taskId);
  return [
    {
      id: "task",
      kind: "task",
      load: async () => {
        const tasks = await listAll(async (page) => {
          const res = await api.projectAdmin.listTasks({ projectId, ...page });
          return { items: res.tasks, nextPageToken: res.nextPageToken };
        });
        return tasks
          .filter((task) => task.parentTaskId === taskId)
          .map((task) => ({
            key: `task/${task.taskId}`,
            kind: "task" as const,
            name: task.description,
            environment: "",
            status: task.status,
            taskId: task.taskId,
          }));
      },
    },
    {
      id: "bucket",
      kind: "bucket",
      service: "storage",
      load: async () =>
        rows(
          "bucket",
          owned(
            await listAll(async (page) => {
              const res = await api.storageAdmin.listBuckets({ projectId, ...page });
              return { items: res.buckets, nextPageToken: res.nextPageToken };
            }),
          ),
        ),
    },
    {
      id: "secret",
      kind: "secret",
      service: "secret",
      load: async () =>
        rows(
          "secret",
          owned(
            await listAll(async (page) => {
              const res = await api.secretAdmin.listSecrets({ projectId, ...page });
              return { items: res.secrets, nextPageToken: res.nextPageToken };
            }),
          ),
        ),
    },
    {
      id: "topic",
      kind: "topic",
      service: "pubsub",
      load: async () =>
        rows(
          "topic",
          owned(
            await listAll(async (page) => {
              const res = await api.pubsub.listTopics({ projectId, ...page });
              return { items: res.topics, nextPageToken: res.nextPageToken };
            }),
          ),
        ),
    },
    {
      id: "subscription",
      kind: "subscription",
      service: "pubsub",
      load: async () =>
        rows(
          "subscription",
          owned(
            await listAll(async (page) => {
              const res = await api.pubsub.listSubscriptions({ projectId, ...page });
              return { items: res.subscriptions, nextPageToken: res.nextPageToken };
            }),
          ),
        ),
    },
    {
      id: "customDomain",
      kind: "customDomain",
      service: "routing",
      load: async () => {
        const domains = owned(
          await listAll(async (page) => {
            const res = await api.routing.listCustomDomains({ projectId, ...page });
            return { items: res.customDomains, nextPageToken: res.nextPageToken };
          }),
        );
        return rows(
          "customDomain",
          domains.map((domain) => ({ name: domain.hostname, status: domain.status })),
        );
      },
    },
  ];
}

function environmentSources(
  api: ApiClients,
  projectId: string,
  environment: { environmentId: string; name: string },
): Source[] {
  const scope = { projectId, environmentId: environment.environmentId };
  const source = (kind: ResourceKind, service: string, load: () => Promise<Named[]>): Source => ({
    id: `${kind}/${environment.environmentId}`,
    kind,
    service,
    load: async () => rows(kind, await load(), environment.name),
  });
  return [
    source("application", "application", () =>
      listAll(async (page) => {
        const res = await api.applicationAdmin.listApplications({ ...scope, ...page });
        return { items: res.applications, nextPageToken: res.nextPageToken };
      }),
    ),
    source("job", "application", () =>
      listAll(async (page) => {
        const res = await api.jobAdmin.listJobs({ ...scope, ...page });
        return { items: res.jobs, nextPageToken: res.nextPageToken };
      }),
    ),
    source("function", "function", () =>
      listAll(async (page) => {
        const res = await api.functionAdmin.listFunctions({ ...scope, ...page });
        return { items: res.functions, nextPageToken: res.nextPageToken };
      }),
    ),
    source("database", "database", () =>
      listAll(async (page) => {
        const res = await api.databaseAdmin.listDatabases({ ...scope, ...page });
        return { items: res.databases, nextPageToken: res.nextPageToken };
      }),
    ),
    source("kv", "kv", () =>
      listAll(async (page) => {
        const res = await api.kvAdmin.listKVStores({ ...scope, ...page });
        return { items: res.kvStores, nextPageToken: res.nextPageToken };
      }),
    ),
    source("workspace", "workspace", () =>
      listAll(async (page) => {
        const res = await api.workspaceAdmin.listWorkspaces({ ...scope, ...page });
        return { items: res.workspaces, nextPageToken: res.nextPageToken };
      }),
    ),
  ];
}

// What a Task owns (ADR-0157), read from each service's own list: its
// Environments with what runs in them, the resources created with its task_id,
// and its child Tasks. No service offers a "by task" query, so lists are read
// whole and filtered here.
export function useTaskResources(
  api: ApiClients,
  projectId: string,
  taskId: string,
  refetchInterval: number | false,
): TaskResources {
  // Same key as ServiceGate, so both share one answer.
  const enabledQuery = useQuery({
    queryKey: ["enabled-services", projectId],
    queryFn: async () => await api.projectAdmin.listEnabledServices({ projectId }),
  });
  const environmentsQuery = useQuery({
    queryKey: ["environments", projectId, "all"],
    queryFn: async () =>
      await listAll(async (page) => {
        const res = await api.projectAdmin.listEnvironments({ projectId, ...page });
        return { items: res.environments, nextPageToken: res.nextPageToken };
      }),
    refetchInterval,
  });
  const environments = (environmentsQuery.data ?? []).filter((environment) => environment.taskId === taskId);

  // When the enabled services cannot be read, ask every service and let each
  // list report its own failure.
  const enabled = enabledQuery.data && new Set(enabledQuery.data.enabledServices.map((s) => s.serviceName));
  const sources = enabledQuery.isPending
    ? []
    : [
        ...projectSources(api, projectId, taskId),
        ...environments.flatMap((environment) => environmentSources(api, projectId, environment)),
      ].filter((source) => !source.service || !enabled || enabled.has(source.service));

  const results = useQueries({
    queries: sources.map((source) => ({
      queryKey: ["task-resources", projectId, taskId, source.id],
      queryFn: source.load,
      refetchInterval,
    })),
  });

  const environmentRows = environments.map((environment) => ({
    key: `environment/${environment.environmentId}`,
    kind: "environment" as const,
    name: environment.name,
    environment: "",
    status: environment.status,
  }));
  const failed = sources.filter((_, index) => results[index]?.isError).map((source) => source.kind);

  return {
    resources: [...environmentRows, ...results.flatMap((result) => result.data ?? [])],
    failedKinds: [...new Set(environmentsQuery.isError ? ["environment" as const, ...failed] : failed)],
    isLoading: enabledQuery.isPending || environmentsQuery.isPending || results.some((result) => result.isPending),
  };
}
