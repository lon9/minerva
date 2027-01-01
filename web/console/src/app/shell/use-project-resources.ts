import type { ApiClients } from "@minerva/api-client";
import { useQuery } from "@tanstack/react-query";
import { serviceAccountsQueryKey } from "../../features/iam/service-account-model";
import { listAllTopics, topicsQueryKey } from "../../features/pubsub/pubsub-model";
import { listAllRepositories } from "../../features/registry/list-all-pages";
import { repositoryPath } from "../../features/registry/repository-path";
import { bucketPath } from "../../features/storage/object-path";
import { formatScopedParam } from "../../lib/routing/scoped-id";
import type { CommandResource } from "./command-items";

interface Input {
  apiClients: ApiClients;
  /** Loaded only once the palette is open. */
  enabled: boolean;
  projectId: string;
  /** `/o/:org/p/:project[/sub]`. */
  paths: (sub: string) => string;
  labels: {
    repository: (name: string) => string;
    bucket: (name: string) => string;
    topic: (name: string) => string;
    serviceAccount: (name: string) => string;
  };
}

/**
 * The Project-scoped resources that have a detail route (Repositories, Buckets,
 * Topics, Service Accounts) as palette entries; none outside a Project.
 *
 * The query keys are the list screens' own, so an open list costs no extra
 * request. A service that is not enabled for the Project fails its own query
 * only (no retry: that failure is a settled answer), the other kinds still show.
 */
export function useProjectResources({ apiClients, enabled, projectId, paths, labels }: Input): CommandResource[] {
  const active = enabled && projectId !== "";
  const options = { enabled: active, retry: false } as const;

  const repositories = useQuery({
    queryKey: ["repositories", projectId],
    queryFn: async () => await listAllRepositories(apiClients.registryAdmin, projectId),
    ...options,
  }).data;
  const buckets = useQuery({
    queryKey: ["buckets", projectId],
    queryFn: async () => await apiClients.storageAdmin.listBuckets({ projectId }),
    ...options,
  }).data;
  const topics = useQuery({
    queryKey: topicsQueryKey(projectId),
    queryFn: async () => await listAllTopics(apiClients, projectId),
    ...options,
  }).data;
  const serviceAccounts = useQuery({
    queryKey: serviceAccountsQueryKey(projectId),
    queryFn: async () => await apiClients.iamAdmin.listServiceAccounts({ projectId }),
    ...options,
  }).data;

  return [
    ...(repositories?.repositories ?? []).map<CommandResource>((name) => ({
      id: `repository:${name}`,
      label: labels.repository(name),
      keywords: [name, "repository"],
      to: paths(`registry/${repositoryPath(name)}`),
    })),
    ...(buckets?.buckets ?? []).map<CommandResource>(({ name }) => ({
      id: `bucket:${name}`,
      label: labels.bucket(name),
      keywords: [name, "bucket"],
      to: paths(`storage/${bucketPath(name)}`),
    })),
    ...(topics ?? []).map<CommandResource>(({ topicId: id, name }) => ({
      id: `topic:${id}`,
      label: labels.topic(name),
      keywords: [name, "topic"],
      to: paths(`pubsub/topics/${formatScopedParam(name, id)}`),
    })),
    ...(serviceAccounts?.serviceAccounts ?? []).map<CommandResource>(({ serviceAccountId: id, name }) => ({
      id: `service-account:${id}`,
      label: labels.serviceAccount(name),
      keywords: [name, "service account"],
      to: paths(`iam/service-accounts/${formatScopedParam(name, id)}`),
    })),
  ];
}
