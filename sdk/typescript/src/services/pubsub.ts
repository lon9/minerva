import type { Client } from "../client.js";
import { PubSubService } from "../gen/paas/pubsub/v1/pubsub_pb.js";
import { type PollOptions, pollUntil, pollUntilGone } from "../poll.js";
import { isBlocked, isSettled } from "../status.js";
import { type In, listAll } from "./util.js";

type ListOf<F extends (...args: never[]) => unknown> = Omit<In<F>, "pageToken">;

/** 1:1 wrapper over PubSubService. */
export function pubsubClient(client: Client) {
  const svc = client.service(PubSubService);
  return {
    createTopic: (req: In<typeof svc.createTopic>) => svc.createTopic(req),
    getTopic: (req: In<typeof svc.getTopic>) => svc.getTopic(req),
    /** Waits until the Topic settles or is blocked. */
    waitTopic: (req: In<typeof svc.getTopic>, poll: PollOptions = {}) =>
      pollUntil(
        (signal) => svc.getTopic(req, { signal }),
        (r) => isSettled(r.status) || isBlocked(r.status),
        poll,
      ),
    /** Waits until it is gone; rejects when the deletion is blocked. */
    waitTopicDeleted: (req: In<typeof svc.getTopic>, poll: PollOptions = {}) =>
      pollUntilGone((signal) => svc.getTopic(req, { signal }), poll),
    listTopics: (req: ListOf<typeof svc.listTopics>) =>
      listAll(req, async (r) => {
        const res = await svc.listTopics(r);
        return { items: res.topics, nextPageToken: res.nextPageToken };
      }),
    updateTopic: (req: In<typeof svc.updateTopic>) => svc.updateTopic(req),
    deleteTopic: async (req: In<typeof svc.deleteTopic>) => (await svc.deleteTopic(req)).topic,
    createSubscription: (req: In<typeof svc.createSubscription>) => svc.createSubscription(req),
    getSubscription: (req: In<typeof svc.getSubscription>) => svc.getSubscription(req),
    /** Waits until the Subscription settles or is blocked. */
    waitSubscription: (req: In<typeof svc.getSubscription>, poll: PollOptions = {}) =>
      pollUntil(
        (signal) => svc.getSubscription(req, { signal }),
        (r) => isSettled(r.status) || isBlocked(r.status),
        poll,
      ),
    /** Waits until it is gone; rejects when the deletion is blocked. */
    waitSubscriptionDeleted: (req: In<typeof svc.getSubscription>, poll: PollOptions = {}) =>
      pollUntilGone((signal) => svc.getSubscription(req, { signal }), poll),
    listSubscriptions: (req: ListOf<typeof svc.listSubscriptions>) =>
      listAll(req, async (r) => {
        const res = await svc.listSubscriptions(r);
        return { items: res.subscriptions, nextPageToken: res.nextPageToken };
      }),
    updateSubscription: (req: In<typeof svc.updateSubscription>) => svc.updateSubscription(req),
    deleteSubscription: async (req: In<typeof svc.deleteSubscription>) =>
      (await svc.deleteSubscription(req)).subscription,
    issueCredentials: (req: In<typeof svc.issueCredentials>) => svc.issueCredentials(req),
    revokeCredentials: async (req: In<typeof svc.revokeCredentials>): Promise<void> => {
      await svc.revokeCredentials(req);
    },
    getUsage: (req: In<typeof svc.getUsage>) => svc.getUsage(req),
    /** Publishes a message and returns its sequence number. */
    publishMessage: async (req: In<typeof svc.publishMessage>): Promise<bigint> =>
      (await svc.publishMessage(req)).sequence,
    peekMessages: (req: In<typeof svc.peekMessages>) => svc.peekMessages(req),
    getLimits: async (req: In<typeof svc.getLimits>) => (await svc.getLimits(req)).limits,
  };
}

export type PubSubClient = ReturnType<typeof pubsubClient>;
