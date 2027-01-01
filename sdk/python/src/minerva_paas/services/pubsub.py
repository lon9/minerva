"""1:1 wrapper over PubSub.

Written once from sdk/typescript/src/services/pubsub.ts; requests and responses are the protobuf
messages of the generated clients under gen/paas/."""

from __future__ import annotations

from collections.abc import AsyncGenerator

import minerva_paas.gen.paas.common.v1.limits_pb2 as limits_pb2
import minerva_paas.gen.paas.pubsub.v1.pubsub_connect as pubsub_connect
import minerva_paas.gen.paas.pubsub.v1.pubsub_pb2 as pubsub_pb2

from ..client import Client
from ..poll import poll_until, poll_until_gone
from ..status import is_blocked, is_settled
from .util import list_all


class PubSubClient:
    """1:1 wrapper over PubSub (request and response are the generated protobuf messages)."""

    def __init__(self, client: Client) -> None:
        self._svc = client.service(pubsub_connect.PubSubServiceClient)

    async def create_topic(self, req: pubsub_pb2.CreateTopicRequest) -> pubsub_pb2.Topic:
        return await self._svc.create_topic(req)

    async def get_topic(self, req: pubsub_pb2.GetTopicRequest) -> pubsub_pb2.Topic:
        return await self._svc.get_topic(req)

    async def wait_topic(
        self,
        req: pubsub_pb2.GetTopicRequest,
        *,
        interval: float | None = None,
        timeout: float | None = None,  # noqa: ASYNC109
    ) -> pubsub_pb2.Topic:
        """Waits until the Topic settles or is blocked."""
        return await poll_until(
            lambda: self.get_topic(req),
            lambda r: is_settled(r.status) or is_blocked(r.status),
            interval=interval,
            timeout=timeout,
        )

    async def wait_topic_deleted(
        self,
        req: pubsub_pb2.GetTopicRequest,
        *,
        interval: float | None = None,
        timeout: float | None = None,  # noqa: ASYNC109
    ) -> None:
        """Waits until it is gone; fails when the deletion is blocked."""
        await poll_until_gone(lambda: self.get_topic(req), interval=interval, timeout=timeout)

    def list_topics(self, req: pubsub_pb2.ListTopicsRequest) -> AsyncGenerator[pubsub_pb2.Topic, None]:
        return list_all(req, self._svc.list_topics, lambda res: res.topics, lambda res: res.next_page_token)

    async def update_topic(self, req: pubsub_pb2.UpdateTopicRequest) -> pubsub_pb2.Topic:
        return await self._svc.update_topic(req)

    async def delete_topic(self, req: pubsub_pb2.DeleteTopicRequest) -> pubsub_pb2.Topic:
        res = await self._svc.delete_topic(req)
        return res.topic

    async def create_subscription(self, req: pubsub_pb2.CreateSubscriptionRequest) -> pubsub_pb2.Subscription:
        return await self._svc.create_subscription(req)

    async def get_subscription(self, req: pubsub_pb2.GetSubscriptionRequest) -> pubsub_pb2.Subscription:
        return await self._svc.get_subscription(req)

    async def wait_subscription(
        self,
        req: pubsub_pb2.GetSubscriptionRequest,
        *,
        interval: float | None = None,
        timeout: float | None = None,  # noqa: ASYNC109
    ) -> pubsub_pb2.Subscription:
        """Waits until the Subscription settles or is blocked."""
        return await poll_until(
            lambda: self.get_subscription(req),
            lambda r: is_settled(r.status) or is_blocked(r.status),
            interval=interval,
            timeout=timeout,
        )

    async def wait_subscription_deleted(
        self,
        req: pubsub_pb2.GetSubscriptionRequest,
        *,
        interval: float | None = None,
        timeout: float | None = None,  # noqa: ASYNC109
    ) -> None:
        """Waits until it is gone; fails when the deletion is blocked."""
        await poll_until_gone(lambda: self.get_subscription(req), interval=interval, timeout=timeout)

    def list_subscriptions(
        self, req: pubsub_pb2.ListSubscriptionsRequest
    ) -> AsyncGenerator[pubsub_pb2.Subscription, None]:
        return list_all(
            req, self._svc.list_subscriptions, lambda res: res.subscriptions, lambda res: res.next_page_token
        )

    async def update_subscription(self, req: pubsub_pb2.UpdateSubscriptionRequest) -> pubsub_pb2.Subscription:
        return await self._svc.update_subscription(req)

    async def delete_subscription(self, req: pubsub_pb2.DeleteSubscriptionRequest) -> pubsub_pb2.Subscription:
        res = await self._svc.delete_subscription(req)
        return res.subscription

    async def issue_credentials(
        self, req: pubsub_pb2.IssueCredentialsRequest
    ) -> pubsub_pb2.IssueCredentialsResponse:
        return await self._svc.issue_credentials(req)

    async def revoke_credentials(self, req: pubsub_pb2.RevokeCredentialsRequest) -> None:
        await self._svc.revoke_credentials(req)

    async def get_usage(self, req: pubsub_pb2.GetUsageRequest) -> pubsub_pb2.GetUsageResponse:
        return await self._svc.get_usage(req)

    async def publish_message(self, req: pubsub_pb2.PublishMessageRequest) -> int:
        res = await self._svc.publish_message(req)
        return res.sequence

    async def peek_messages(self, req: pubsub_pb2.PeekMessagesRequest) -> pubsub_pb2.PeekMessagesResponse:
        return await self._svc.peek_messages(req)

    async def get_limits(self, req: pubsub_pb2.GetLimitsRequest) -> list[limits_pb2.ResourceLimit]:
        res = await self._svc.get_limits(req)
        return list(res.limits)
