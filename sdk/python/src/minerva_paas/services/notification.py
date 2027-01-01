"""1:1 wrapper over Notification.

Written once from sdk/typescript/src/services/notification.ts; requests and responses are the protobuf
messages of the generated clients under gen/paas/."""

from __future__ import annotations

from collections.abc import AsyncGenerator, AsyncIterator

import minerva_paas.gen.paas.notification.v1.notification_connect as notification_connect
import minerva_paas.gen.paas.notification.v1.notification_destination_pb2 as notification_destination_pb2
import minerva_paas.gen.paas.notification.v1.notification_pb2 as notification_pb2

from ..client import Client
from .util import list_all


class NotificationClient:
    """1:1 wrapper over Notification (request and response are the generated protobuf messages)."""

    def __init__(self, client: Client) -> None:
        self._svc = client.service(notification_connect.NotificationServiceClient)

    def list_notifications(
        self, req: notification_pb2.ListNotificationsRequest | None = None
    ) -> AsyncGenerator[notification_pb2.Notification, None]:
        return list_all(
            req or notification_pb2.ListNotificationsRequest(),
            self._svc.list_notifications,
            lambda res: res.notifications,
            lambda res: res.next_page_token,
        )

    def watch_notifications(self) -> AsyncIterator[notification_pb2.Notification]:
        return self._svc.watch_notifications(notification_pb2.WatchNotificationsRequest())

    async def mark_as_read(self, req: notification_pb2.MarkAsReadRequest) -> None:
        await self._svc.mark_as_read(req)

    async def mark_all_as_read(self) -> int:
        res = await self._svc.mark_all_as_read(notification_pb2.MarkAllAsReadRequest())
        return res.marked_count

    async def get_unread_count(self) -> int:
        res = await self._svc.get_unread_count(notification_pb2.GetUnreadCountRequest())
        return res.unread_count

    async def create_destination(
        self, req: notification_destination_pb2.CreateDestinationRequest
    ) -> notification_destination_pb2.Destination:
        res = await self._svc.create_destination(req)
        return res.destination

    async def list_destinations(
        self, req: notification_destination_pb2.ListDestinationsRequest
    ) -> list[notification_destination_pb2.Destination]:
        res = await self._svc.list_destinations(req)
        return list(res.destinations)

    async def get_destination(
        self, req: notification_destination_pb2.GetDestinationRequest
    ) -> notification_destination_pb2.Destination:
        res = await self._svc.get_destination(req)
        return res.destination

    async def update_destination(
        self, req: notification_destination_pb2.UpdateDestinationRequest
    ) -> notification_destination_pb2.Destination:
        res = await self._svc.update_destination(req)
        return res.destination

    async def delete_destination(self, req: notification_destination_pb2.DeleteDestinationRequest) -> None:
        await self._svc.delete_destination(req)

    async def test_destination(
        self, req: notification_destination_pb2.TestDestinationRequest
    ) -> notification_destination_pb2.TestDestinationResponse:
        return await self._svc.test_destination(req)
