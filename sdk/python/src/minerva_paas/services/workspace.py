"""1:1 wrapper over WorkspaceService.

Written once from sdk/typescript/src/services/workspace.ts; requests and responses are the protobuf
messages of the generated clients under gen/paas/."""

from __future__ import annotations

from collections.abc import AsyncGenerator

import minerva_paas.gen.paas.workspace.v1.workspace_connect as workspace_connect
import minerva_paas.gen.paas.workspace.v1.workspace_pb2 as workspace_pb2

from ..client import Client
from ..poll import poll_until
from ..status import is_settled
from .util import DEFAULT_CREATE_RETRY, RetryOptions, list_all, retry_unavailable

# A call that runs in the Pod may take longer than the 30 s a call gets by default: the server allows
# a command 30 s unless asked otherwise, and at most 45 s. Its deadline is that limit plus a margin
# for the answer to come back.
_DEFAULT_COMMAND_SECONDS = 30
_MAX_COMMAND_SECONDS = 45
_ANSWER_MARGIN_SECONDS = 15


def _deadline_ms(command_seconds: int) -> int:
    return (command_seconds + _ANSWER_MARGIN_SECONDS) * 1000


class WorkspaceClient:
    """1:1 wrapper over WorkspaceService (requests and responses are the generated messages)."""

    def __init__(self, client: Client, *, create_retry: RetryOptions = DEFAULT_CREATE_RETRY) -> None:
        self._retry = create_retry
        self._svc = client.service(workspace_connect.WorkspaceServiceClient)

    async def create_workspace(self, req: workspace_pb2.CreateWorkspaceRequest) -> workspace_pb2.Workspace:
        return await retry_unavailable(lambda: self._svc.create_workspace(req), self._retry)

    async def get_workspace(self, req: workspace_pb2.GetWorkspaceRequest) -> workspace_pb2.Workspace:
        return await self._svc.get_workspace(req)

    def list_workspaces(
        self, req: workspace_pb2.ListWorkspacesRequest
    ) -> AsyncGenerator[workspace_pb2.Workspace, None]:
        return list_all(
            req, self._svc.list_workspaces, lambda res: res.workspaces, lambda res: res.next_page_token
        )

    async def list_workspace_images(
        self, req: workspace_pb2.ListWorkspaceImagesRequest
    ) -> workspace_pb2.ListWorkspaceImagesResponse:
        return await self._svc.list_workspace_images(req)

    async def delete_workspace(
        self, req: workspace_pb2.DeleteWorkspaceRequest
    ) -> workspace_pb2.DeleteWorkspaceResponse:
        return await self._svc.delete_workspace(req)

    async def exec_command(self, req: workspace_pb2.ExecCommandRequest) -> workspace_pb2.ExecCommandResponse:
        """Runs one command. It is never retried: sending it again runs it again."""
        seconds = req.timeout_seconds or _DEFAULT_COMMAND_SECONDS
        return await self._svc.exec_command(req, timeout_ms=_deadline_ms(seconds))

    async def start_exec(self, req: workspace_pb2.StartExecRequest) -> workspace_pb2.StartExecResponse:
        """Starts a command that may outlive the call and returns its exec_id. Never retried."""
        return await self._svc.start_exec(req)

    async def get_exec(self, req: workspace_pb2.GetExecRequest) -> workspace_pb2.GetExecResponse:
        """Reads the state and output of a started command; wait_seconds waits for it to end first."""
        return await self._svc.get_exec(req, timeout_ms=_deadline_ms(req.wait_seconds))

    async def write_file(self, req: workspace_pb2.WriteFileRequest) -> workspace_pb2.WriteFileResponse:
        return await self._svc.write_file(req, timeout_ms=_deadline_ms(_MAX_COMMAND_SECONDS))

    async def read_file(self, req: workspace_pb2.ReadFileRequest) -> workspace_pb2.ReadFileResponse:
        return await self._svc.read_file(req, timeout_ms=_deadline_ms(_MAX_COMMAND_SECONDS))

    async def wait_workspace(
        self,
        req: workspace_pb2.GetWorkspaceRequest,
        *,
        interval: float | None = None,
        timeout: float | None = None,  # noqa: ASYNC109
    ) -> workspace_pb2.Workspace:
        """Waits until the workspace settles (Available/Failed) and returns it."""
        return await poll_until(
            lambda: self.get_workspace(req),
            lambda w: is_settled(w.status),
            interval=interval,
            timeout=timeout,
        )
