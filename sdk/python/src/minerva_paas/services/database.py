"""1:1 wrapper over Database.

Written once from sdk/typescript/src/services/database.ts; requests and responses are the protobuf
messages of the generated clients under gen/paas/."""

from __future__ import annotations

from collections.abc import AsyncGenerator

from connectrpc.code import Code
from connectrpc.errors import ConnectError

import minerva_paas.gen.paas.database.v1.database_connect as database_connect
import minerva_paas.gen.paas.database.v1.database_pb2 as database_pb2

from ..client import Client
from ..poll import poll_until, poll_until_gone
from ..status import is_settled
from .util import DEFAULT_CREATE_RETRY, RetryOptions, list_all, retry_unavailable


class DatabaseClient:
    """1:1 wrapper over Database (request and response are the generated protobuf messages)."""

    def __init__(self, client: Client, *, create_retry: RetryOptions = DEFAULT_CREATE_RETRY) -> None:
        self._retry = create_retry
        self._svc = client.service(database_connect.DatabaseServiceClient)

    async def create_database(self, req: database_pb2.CreateDatabaseRequest) -> database_pb2.Database:
        return await retry_unavailable(lambda: self._svc.create_database(req), self._retry)

    async def get_database(self, req: database_pb2.GetDatabaseRequest) -> database_pb2.Database:
        return await self._svc.get_database(req)

    def list_databases(
        self, req: database_pb2.ListDatabasesRequest
    ) -> AsyncGenerator[database_pb2.Database, None]:
        return list_all(
            req, self._svc.list_databases, lambda res: res.databases, lambda res: res.next_page_token
        )

    async def update_database(self, req: database_pb2.UpdateDatabaseRequest) -> database_pb2.Database:
        return await self._svc.update_database(req)

    async def delete_database(
        self, req: database_pb2.DeleteDatabaseRequest
    ) -> database_pb2.DeleteDatabaseResponse:
        return await self._svc.delete_database(req)

    async def stop_database(self, req: database_pb2.StopDatabaseRequest) -> database_pb2.Database:
        return await self._svc.stop_database(req)

    async def start_database(self, req: database_pb2.StartDatabaseRequest) -> database_pb2.Database:
        return await self._svc.start_database(req)

    async def get_connection_info(
        self, req: database_pb2.GetConnectionInfoRequest
    ) -> database_pb2.ConnectionInfo:
        return await self._svc.get_connection_info(req)

    async def read_database_credentials(
        self, req: database_pb2.ReadDatabaseCredentialsRequest
    ) -> database_pb2.DatabaseCredentials:
        return await self._svc.read_database_credentials(req)

    async def rotate_database_credentials(
        self, req: database_pb2.RotateDatabaseCredentialsRequest
    ) -> database_pb2.RotateDatabaseCredentialsResponse:
        return await self._svc.rotate_database_credentials(req)

    def list_backups(self, req: database_pb2.ListBackupsRequest) -> AsyncGenerator[database_pb2.Backup, None]:
        return list_all(req, self._svc.list_backups, lambda res: res.backups, lambda res: res.next_page_token)

    async def wait_backup(
        self,
        req: database_pb2.ListBackupsRequest,
        backup_id: str,
        *,
        interval: float | None = None,
        timeout: float | None = None,  # noqa: ASYNC109
    ) -> database_pb2.Backup:
        """Waits until the backup settles; one missing from the list is NOT_FOUND (there is no GetBackup)."""

        async def find() -> database_pb2.Backup:
            # list_all advances the request's page token, so each read gets its own copy.
            page = database_pb2.ListBackupsRequest()
            page.CopyFrom(req)
            async for backup in self.list_backups(page):
                if backup.backup_id == backup_id:
                    return backup
            raise ConnectError(Code.NOT_FOUND, f"backup {backup_id} is not listed")

        return await poll_until(find, lambda b: is_settled(b.status), interval=interval, timeout=timeout)

    async def wait_database_deleted(
        self,
        req: database_pb2.GetDatabaseRequest,
        *,
        interval: float | None = None,
        timeout: float | None = None,  # noqa: ASYNC109
    ) -> None:
        """Waits until it is gone; fails when the deletion is blocked."""
        await poll_until_gone(lambda: self.get_database(req), interval=interval, timeout=timeout)

    async def trigger_backup(self, req: database_pb2.TriggerBackupRequest) -> database_pb2.Backup:
        return await self._svc.trigger_backup(req)

    async def get_usage(self, req: database_pb2.GetUsageRequest) -> database_pb2.DatabaseUsage:
        return await self._svc.get_usage(req)

    async def list_restore_points(
        self, req: database_pb2.ListRestorePointsRequest
    ) -> database_pb2.RestorePoints:
        return await self._svc.list_restore_points(req)

    async def wait_database(
        self,
        req: database_pb2.GetDatabaseRequest,
        *,
        interval: float | None = None,
        timeout: float | None = None,  # noqa: ASYNC109
    ) -> database_pb2.Database:
        """Waits until the database settles (Available/Failed/Stopped/Deleted) and returns it."""
        return await poll_until(
            lambda: self.get_database(req), lambda d: is_settled(d.status), interval=interval, timeout=timeout
        )
