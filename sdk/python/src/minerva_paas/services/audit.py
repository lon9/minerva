"""1:1 wrapper over Audit.

Written once from sdk/typescript/src/services/audit.ts; requests and responses are the protobuf
messages of the generated clients under gen/paas/."""

from __future__ import annotations

from collections.abc import AsyncGenerator

import minerva_paas.gen.paas.audit.v1.audit_connect as audit_connect
import minerva_paas.gen.paas.audit.v1.audit_pb2 as audit_pb2

from ..client import Client
from .util import list_all


class AuditClient:
    """1:1 wrapper over Audit (request and response are the generated protobuf messages)."""

    def __init__(self, client: Client) -> None:
        self._svc = client.service(audit_connect.AuditServiceClient)

    def list_audit_events(
        self, req: audit_pb2.ListAuditEventsRequest
    ) -> AsyncGenerator[audit_pb2.AuditEvent, None]:
        return list_all(
            req, self._svc.list_audit_events, lambda res: res.events, lambda res: res.next_page_token
        )

    async def get_audit_event(self, req: audit_pb2.GetAuditEventRequest) -> audit_pb2.AuditEvent:
        return await self._svc.get_audit_event(req)

    async def get_retention_policy(
        self, req: audit_pb2.GetRetentionPolicyRequest
    ) -> audit_pb2.RetentionPolicy:
        return await self._svc.get_retention_policy(req)

    async def update_retention_policy(
        self, req: audit_pb2.UpdateRetentionPolicyRequest
    ) -> audit_pb2.RetentionPolicy:
        return await self._svc.update_retention_policy(req)

    async def get_archive_signing_keys(
        self, req: audit_pb2.GetArchiveSigningKeysRequest
    ) -> list[audit_pb2.ArchiveSigningKey]:
        res = await self._svc.get_archive_signing_keys(req)
        return list(res.keys)
