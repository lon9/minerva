import { type ApiClients, ResourcePhase } from "@minerva/api-client";
import { Route, Routes } from "react-router-dom";
import { vi } from "vitest";
import { CurrentProjectProvider } from "../../lib/current-project-context";
import { renderFeature } from "../../test/render-feature";
import { PubSubRoutes } from "./pubsub-routes";

export const PROJECT_ID = "project-1";
export const TOPIC_ID = "11111111-1111-4111-8111-111111111111";
export const SUB_ID = "22222222-2222-4222-8222-222222222222";
export const PUBSUB_ROUTE = "/o/acme-o1/p/web-p1/pubsub";
export const TOPIC_ROUTE = `${PUBSUB_ROUTE}/topics/orders-${TOPIC_ID}`;

export const ACTIVE = { phase: ResourcePhase.AVAILABLE, reason: "Active", message: "" };
export const DELETING = { phase: ResourcePhase.DELETING, reason: "Deleting", message: "" };

export const topic = (overrides: Record<string, unknown> = {}) => ({
  topicId: TOPIC_ID,
  name: "orders",
  status: ACTIVE,
  retentionSeconds: 604800n,
  maxBytes: 1073741824n,
  maxMsgBytes: 1048576n,
  etag: "topic-etag-1",
  ...overrides,
});

export const subscription = (overrides: Record<string, unknown> = {}) => ({
  subscriptionId: SUB_ID,
  topicId: TOPIC_ID,
  name: "billing",
  status: ACTIVE,
  ackWaitSeconds: 30n,
  maxDeliver: 5,
  etag: "sub-etag-1",
  ...overrides,
});

export function createMockApiClients(overrides: Record<string, unknown> = {}): ApiClients {
  return {
    pubsub: {
      listTopics: vi.fn().mockResolvedValue({ topics: [], nextPageToken: "" }),
      listSubscriptions: vi.fn().mockResolvedValue({ subscriptions: [], nextPageToken: "" }),
      getTopic: vi.fn().mockResolvedValue(topic()),
      createTopic: vi.fn().mockResolvedValue({}),
      updateTopic: vi.fn().mockResolvedValue({}),
      updateSubscription: vi.fn().mockResolvedValue({}),
      deleteTopic: vi.fn().mockResolvedValue({}),
      createSubscription: vi.fn().mockResolvedValue({}),
      deleteSubscription: vi.fn().mockResolvedValue({}),
      getUsage: vi.fn().mockResolvedValue({ retainedBytes: 2048n, retainedMessages: 7n, connections: 3 }),
      getLimits: vi.fn().mockResolvedValue({
        limits: [
          { resource: "topics", limit: 20, used: 3 },
          { resource: "subscriptions", limit: 100, used: 7 },
        ],
      }),
      publishMessage: vi.fn().mockResolvedValue({ sequence: 42n }),
      peekMessages: vi.fn().mockResolvedValue({ messages: [], ackFloorSequence: 0n }),
      ...overrides,
    } as any,
  } as unknown as ApiClients;
}

export function renderPubSub(apiClients: ApiClients, route = PUBSUB_ROUTE) {
  return renderFeature(
    <CurrentProjectProvider projectId={PROJECT_ID}>
      <Routes>
        <Route path="/o/:org/p/:project/pubsub/*" element={<PubSubRoutes apiClients={apiClients} />} />
      </Routes>
    </CurrentProjectProvider>,
    { route },
  );
}
