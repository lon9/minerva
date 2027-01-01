import {
  type ApiClients,
  ResourcePhase,
  type ResourceStatus,
  type Subscription,
  type Topic,
} from "@minerva/api-client";
import type { StatusTone } from "@minerva/ui";

const SIZE_UNITS = ["B", "KiB", "MiB", "GiB", "TiB"];
const SIZE_STEP = 1024;
export const SECONDS_PER_DAY = 86400;

export function formatBytes(bytes: bigint): string {
  let value = Number(bytes);
  let unit = 0;
  while (value >= SIZE_STEP && unit < SIZE_UNITS.length - 1) {
    value /= SIZE_STEP;
    unit += 1;
  }
  return unit === 0 ? `${value} B` : `${value.toFixed(1)} ${SIZE_UNITS[unit]}`;
}

/** i18n key suffix (`pubsub.state.<key>`) for a resource status (ADR-0136). */
export function stateKey(
  status: ResourceStatus | undefined,
): "pending" | "active" | "deleting" | "deleted" | "unknown" {
  switch (status?.phase) {
    case ResourcePhase.IN_PROGRESS:
      return "pending";
    case ResourcePhase.AVAILABLE:
      return "active";
    case ResourcePhase.DELETING:
      return "deleting";
    case ResourcePhase.DELETED:
      return "deleted";
    default:
      return "unknown";
  }
}

/** States worth filtering on; DELETED rows are not listed, UNKNOWN is a status the server never sends. */
export const STATE_FILTERS: readonly ReturnType<typeof stateKey>[] = ["pending", "active", "deleting"];

const TONE_BY_STATE: Record<ReturnType<typeof stateKey>, StatusTone> = {
  pending: "info",
  active: "success",
  deleting: "muted",
  deleted: "neutral",
  unknown: "neutral",
};

export const stateTone = (status: ResourceStatus | undefined): StatusTone => TONE_BY_STATE[stateKey(status)];

export const isActive = (status: ResourceStatus | undefined): boolean => status?.phase === ResourcePhase.AVAILABLE;

export const isDeleting = (status: ResourceStatus | undefined): boolean =>
  status?.phase === ResourcePhase.DELETING || status?.phase === ResourcePhase.DELETED;

export const topicsQueryKey = (projectId: string) => ["pubsub-topics", projectId] as const;
export const subscriptionsQueryKey = (projectId: string) => ["pubsub-subscriptions", projectId] as const;
export const limitsQueryKey = (projectId: string) => ["pubsub-limits", projectId] as const;
export const usageQueryKey = (projectId: string) => ["pubsub-usage", projectId] as const;

export async function listAllTopics(apiClients: ApiClients, projectId: string): Promise<Topic[]> {
  const topics: Topic[] = [];
  let pageToken = "";
  do {
    const page = await apiClients.pubsub.listTopics({ projectId, pageToken });
    topics.push(...page.topics);
    pageToken = page.nextPageToken;
  } while (pageToken !== "");
  return topics;
}

export async function listAllSubscriptions(apiClients: ApiClients, projectId: string): Promise<Subscription[]> {
  const subscriptions: Subscription[] = [];
  let pageToken = "";
  do {
    const page = await apiClients.pubsub.listSubscriptions({ projectId, pageToken });
    subscriptions.push(...page.subscriptions);
    pageToken = page.nextPageToken;
  } while (pageToken !== "");
  return subscriptions;
}

export interface TopicLimitsForm {
  readonly retentionDays: string;
  readonly maxBytes: string;
  readonly maxMsgBytes: string;
}

export const topicLimitsForm = (topic: Topic): TopicLimitsForm => ({
  retentionDays: String(Number(topic.retentionSeconds) / SECONDS_PER_DAY),
  maxBytes: topic.maxBytes.toString(),
  maxMsgBytes: topic.maxMsgBytes.toString(),
});

const WHOLE_NUMBER = /^\d+$/;
const DECIMAL_NUMBER = /^\d+(\.\d+)?$/;

/**
 * The masked update for the limits that differ from the topic's, or null when the form has an
 * invalid value or nothing changed. A field left as it was is not sent (UpdateTopic changes only
 * the named paths), so a retention set in hours through the CLI is not rounded to days on save.
 */
export function buildTopicUpdate(
  topic: Topic,
  form: TopicLimitsForm,
): {
  resource: { etag: string; retentionSeconds?: bigint; maxBytes?: bigint; maxMsgBytes?: bigint };
  paths: string[];
} | null {
  const initial = topicLimitsForm(topic);
  const resource: { etag: string; retentionSeconds?: bigint; maxBytes?: bigint; maxMsgBytes?: bigint } = {
    etag: topic.etag,
  };
  const paths: string[] = [];
  if (form.retentionDays !== initial.retentionDays) {
    if (!DECIMAL_NUMBER.test(form.retentionDays)) return null;
    resource.retentionSeconds = BigInt(Math.round(Number(form.retentionDays) * SECONDS_PER_DAY));
    paths.push("retention_seconds");
  }
  if (form.maxBytes !== initial.maxBytes) {
    if (!WHOLE_NUMBER.test(form.maxBytes)) return null;
    resource.maxBytes = BigInt(form.maxBytes);
    paths.push("max_bytes");
  }
  if (form.maxMsgBytes !== initial.maxMsgBytes) {
    if (!WHOLE_NUMBER.test(form.maxMsgBytes)) return null;
    resource.maxMsgBytes = BigInt(form.maxMsgBytes);
    paths.push("max_msg_bytes");
  }
  return paths.length === 0 ? null : { resource, paths };
}

export interface SubscriptionLimitsForm {
  readonly ackWaitSeconds: string;
  readonly maxDeliver: string;
}

export const subscriptionLimitsForm = (subscription: Subscription): SubscriptionLimitsForm => ({
  ackWaitSeconds: subscription.ackWaitSeconds.toString(),
  maxDeliver: String(subscription.maxDeliver),
});

/** As buildTopicUpdate, for a subscription's delivery settings. */
export function buildSubscriptionUpdate(
  subscription: Subscription,
  form: SubscriptionLimitsForm,
): { resource: { etag: string; ackWaitSeconds?: bigint; maxDeliver?: number }; paths: string[] } | null {
  const initial = subscriptionLimitsForm(subscription);
  const resource: { etag: string; ackWaitSeconds?: bigint; maxDeliver?: number } = { etag: subscription.etag };
  const paths: string[] = [];
  if (form.ackWaitSeconds !== initial.ackWaitSeconds) {
    if (!WHOLE_NUMBER.test(form.ackWaitSeconds)) return null;
    resource.ackWaitSeconds = BigInt(form.ackWaitSeconds);
    paths.push("ack_wait_seconds");
  }
  if (form.maxDeliver !== initial.maxDeliver) {
    if (!WHOLE_NUMBER.test(form.maxDeliver)) return null;
    resource.maxDeliver = Number(form.maxDeliver);
    paths.push("max_deliver");
  }
  return paths.length === 0 ? null : { resource, paths };
}
