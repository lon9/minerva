"""Waits for resources being created."""

from __future__ import annotations

from collections.abc import Iterator
from typing import Any

import pytest
from connectrpc.code import Code
from connectrpc.errors import ConnectError
from test_services import make

from minerva_paas.gen.paas.application.v1 import volume_pb2
from minerva_paas.gen.paas.common.v1.status_pb2 import ResourcePhase, ResourceStatus
from minerva_paas.gen.paas.database.v1 import database_pb2
from minerva_paas.gen.paas.project.v1 import project_pb2
from minerva_paas.gen.paas.pubsub.v1 import pubsub_pb2
from minerva_paas.gen.paas.routing.v1 import routing_pb2
from minerva_paas.gen.paas.storage.v1 import storage_pb2
from minerva_paas.services import (
    ApplicationClient,
    DatabaseClient,
    ProjectClient,
    PubSubClient,
    RoutingClient,
    StorageClient,
)

CASES = [
    (
        ApplicationClient,
        "wait_volume",
        "get_volume",
        volume_pb2.Volume,
        volume_pb2.GetVolumeRequest,
        ["WaitingForFirstConsumer"],
    ),
    (
        ProjectClient,
        "wait_environment",
        "get_environment",
        project_pb2.Environment,
        project_pb2.GetEnvironmentRequest,
        ["AwaitingProvisioning", "NoWorkloadServiceEnabled"],
    ),
    (StorageClient, "wait_bucket", "get_bucket", storage_pb2.Bucket, storage_pb2.GetBucketRequest, []),
    (PubSubClient, "wait_topic", "get_topic", pubsub_pb2.Topic, pubsub_pb2.GetTopicRequest, []),
    (
        PubSubClient,
        "wait_subscription",
        "get_subscription",
        pubsub_pb2.Subscription,
        pubsub_pb2.GetSubscriptionRequest,
        [],
    ),
    (
        RoutingClient,
        "wait_custom_domain",
        "get_custom_domain",
        routing_pb2.CustomDomain,
        routing_pb2.GetCustomDomainRequest,
        [],
    ),
]


def replying(resource: Any, replies: Iterator[ResourceStatus]) -> Any:
    def handler(_: Any) -> Any:
        return resource(status=next(replies))

    return handler


@pytest.mark.parametrize(("client_cls", "wait", "get", "resource", "request_cls", "parked"), CASES)
async def test_wait_ends_when_there_is_nothing_to_wait_for(
    client_cls: type[Any], wait: str, get: str, resource: Any, request_cls: Any, parked: list[str]
) -> None:
    ends = [
        ResourceStatus(phase=ResourcePhase.RESOURCE_PHASE_AVAILABLE),
        ResourceStatus(phase=ResourcePhase.RESOURCE_PHASE_FAILED),
        *[ResourceStatus(phase=ResourcePhase.RESOURCE_PHASE_IN_PROGRESS, reason=r) for r in parked],
    ]
    for end in ends:
        client, fake = make(client_cls)
        replies = iter(
            [ResourceStatus(phase=ResourcePhase.RESOURCE_PHASE_IN_PROGRESS, reason="Provisioning"), end]
        )
        for stub in fake.stubs.values():
            stub.handlers[get] = replying(resource, replies)

        got = await getattr(client, wait)(request_cls(), interval=0.001, timeout=5)

        assert got.status == end


async def test_wait_backup_returns_the_listed_backup() -> None:
    client, fake = make(DatabaseClient)
    done = database_pb2.Backup(
        backup_id="b1", status=ResourceStatus(phase=ResourcePhase.RESOURCE_PHASE_AVAILABLE)
    )
    for stub in fake.stubs.values():
        stub.handlers["list_backups"] = lambda _: database_pb2.ListBackupsResponse(backups=[done])

    got = await client.wait_backup(database_pb2.ListBackupsRequest(), "b1", interval=0.001, timeout=5)

    assert got == done


async def test_wait_backup_fails_when_the_backup_is_not_listed() -> None:
    client, fake = make(DatabaseClient)
    for stub in fake.stubs.values():
        stub.handlers["list_backups"] = lambda _: database_pb2.ListBackupsResponse()

    with pytest.raises(ConnectError) as err:
        await client.wait_backup(database_pb2.ListBackupsRequest(), "gone", interval=0.001, timeout=5)

    assert err.value.code == Code.NOT_FOUND
