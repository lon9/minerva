"""Waits for resources being deleted."""

from __future__ import annotations

from typing import Any

import pytest
from connectrpc.code import Code
from connectrpc.errors import ConnectError
from test_services import make

from minerva_paas.gen.paas.application.v1 import volume_pb2
from minerva_paas.gen.paas.common.v1.status_pb2 import ResourcePhase, ResourceStatus
from minerva_paas.gen.paas.database.v1 import database_pb2
from minerva_paas.gen.paas.kv.v1 import kv_pb2
from minerva_paas.gen.paas.pubsub.v1 import pubsub_pb2
from minerva_paas.services import ApplicationClient, DatabaseClient, KvClient, PubSubClient

CASES = [
    (ApplicationClient, "wait_volume_deleted", "get_volume", volume_pb2.GetVolumeRequest),
    (DatabaseClient, "wait_database_deleted", "get_database", database_pb2.GetDatabaseRequest),
    (KvClient, "wait_kv_store_deleted", "get_k_v_store", kv_pb2.GetKVStoreRequest),
    (PubSubClient, "wait_topic_deleted", "get_topic", pubsub_pb2.GetTopicRequest),
    (PubSubClient, "wait_subscription_deleted", "get_subscription", pubsub_pb2.GetSubscriptionRequest),
]


def failing(code: Code) -> Any:
    def handler(_: Any) -> Any:
        raise ConnectError(code, "boom")

    return handler


@pytest.mark.parametrize(("client_cls", "wait", "get", "request_cls"), CASES)
async def test_wait_deleted_returns_once_not_found(
    client_cls: type[Any], wait: str, get: str, request_cls: Any
) -> None:
    client, fake = make(client_cls)
    for stub in fake.stubs.values():
        stub.handlers[get] = failing(Code.NOT_FOUND)

    assert await getattr(client, wait)(request_cls(), interval=0.001, timeout=5) is None


async def test_wait_deleted_fails_when_the_deletion_is_blocked() -> None:
    client, fake = make(PubSubClient)
    blocked = ResourceStatus(phase=ResourcePhase.RESOURCE_PHASE_DELETING, reason="DeletionBlocked")
    for stub in fake.stubs.values():
        stub.handlers["get_topic"] = lambda _: pubsub_pb2.Topic(status=blocked)

    with pytest.raises(ConnectError, match="DeletionBlocked"):
        await client.wait_topic_deleted(pubsub_pb2.GetTopicRequest(), interval=0.001, timeout=5)


async def test_wait_deleted_does_not_take_a_permission_error_for_success() -> None:
    client, fake = make(PubSubClient)
    for stub in fake.stubs.values():
        stub.handlers["get_topic"] = failing(Code.PERMISSION_DENIED)

    with pytest.raises(ConnectError) as err:
        await client.wait_topic_deleted(pubsub_pb2.GetTopicRequest(), interval=0.001, timeout=5)

    assert err.value.code == Code.PERMISSION_DENIED
