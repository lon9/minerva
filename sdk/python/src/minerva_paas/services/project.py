"""1:1 wrapper over Project.

Written once from sdk/typescript/src/services/project.ts; requests and responses are the protobuf
messages of the generated clients under gen/paas/."""

from __future__ import annotations

from collections.abc import AsyncGenerator

import minerva_paas.gen.paas.common.v1.status_pb2 as status_pb2
import minerva_paas.gen.paas.project.v1.project_connect as project_connect
import minerva_paas.gen.paas.project.v1.project_pb2 as project_pb2

from ..client import Client
from ..poll import poll_until
from ..status import is_blocked, is_settled
from .util import list_all

# Reasons that leave an Environment in progress until the user takes the next step.
_ENVIRONMENT_PARKED_REASONS = frozenset({"AwaitingProvisioning", "NoWorkloadServiceEnabled"})


class ProjectClient:
    """1:1 wrapper over Project (request and response are the generated protobuf messages)."""

    def __init__(self, client: Client) -> None:
        self._svc = client.service(project_connect.ProjectServiceClient)

    async def create_project(self, req: project_pb2.CreateProjectRequest) -> project_pb2.Project:
        return await self._svc.create_project(req)

    async def get_project(self, req: project_pb2.GetProjectRequest) -> project_pb2.Project:
        return await self._svc.get_project(req)

    def list_projects(
        self, req: project_pb2.ListProjectsRequest | None = None
    ) -> AsyncGenerator[project_pb2.Project, None]:
        return list_all(
            req or project_pb2.ListProjectsRequest(),
            self._svc.list_projects,
            lambda res: res.projects,
            lambda res: res.next_page_token,
        )

    async def update_project(self, req: project_pb2.UpdateProjectRequest) -> project_pb2.Project:
        return await self._svc.update_project(req)

    async def delete_project(self, req: project_pb2.DeleteProjectRequest) -> None:
        await self._svc.delete_project(req)

    async def undelete_project(self, req: project_pb2.UndeleteProjectRequest) -> project_pb2.Project:
        return await self._svc.undelete_project(req)

    async def create_environment(self, req: project_pb2.CreateEnvironmentRequest) -> project_pb2.Environment:
        return await self._svc.create_environment(req)

    async def get_environment(self, req: project_pb2.GetEnvironmentRequest) -> project_pb2.Environment:
        return await self._svc.get_environment(req)

    async def wait_environment(
        self,
        req: project_pb2.GetEnvironmentRequest,
        *,
        interval: float | None = None,
        timeout: float | None = None,  # noqa: ASYNC109
    ) -> project_pb2.Environment:
        """Waits until the Environment settles, is blocked, or waits for its first workload."""
        return await poll_until(
            lambda: self.get_environment(req),
            lambda r: (
                is_settled(r.status) or is_blocked(r.status) or r.status.reason in _ENVIRONMENT_PARKED_REASONS
            ),
            interval=interval,
            timeout=timeout,
        )

    def list_environments(
        self, req: project_pb2.ListEnvironmentsRequest
    ) -> AsyncGenerator[project_pb2.Environment, None]:
        return list_all(
            req, self._svc.list_environments, lambda res: res.environments, lambda res: res.next_page_token
        )

    async def update_environment(self, req: project_pb2.UpdateEnvironmentRequest) -> project_pb2.Environment:
        return await self._svc.update_environment(req)

    async def delete_environment(self, req: project_pb2.DeleteEnvironmentRequest) -> None:
        await self._svc.delete_environment(req)

    async def create_task(self, req: project_pb2.CreateTaskRequest) -> project_pb2.Task:
        return await self._svc.create_task(req)

    async def get_task(self, req: project_pb2.GetTaskRequest) -> project_pb2.Task:
        return await self._svc.get_task(req)

    def list_tasks(self, req: project_pb2.ListTasksRequest) -> AsyncGenerator[project_pb2.Task, None]:
        return list_all(req, self._svc.list_tasks, lambda res: res.tasks, lambda res: res.next_page_token)

    async def extend_task(self, req: project_pb2.ExtendTaskRequest) -> project_pb2.Task:
        return await self._svc.extend_task(req)

    async def close_task(self, req: project_pb2.CloseTaskRequest) -> project_pb2.Task:
        return await self._svc.close_task(req)

    async def enable_service(self, req: project_pb2.EnableServiceRequest) -> project_pb2.EnabledService:
        res = await self._svc.enable_service(req)
        return res.enabled_service

    async def wait_service_active(
        self,
        req: project_pb2.EnableServiceRequest,
        *,
        interval: float | None = None,
        timeout: float | None = None,  # noqa: ASYNC109
    ) -> project_pb2.EnabledService:
        """Waits until authorization has applied the enablement.

        Calls to the service may be refused before that, and calling it to find out
        keeps the refusal cached for a few seconds.
        """

        async def get() -> project_pb2.EnabledService:
            services = await self.list_enabled_services(
                project_pb2.ListEnabledServicesRequest(project_id=req.project_id)
            )
            for s in services:
                if s.service_name == req.service_name:
                    return s
            raise LookupError(f"service {req.service_name!r} is not enabled on project {req.project_id}")

        return await poll_until(
            get,
            lambda s: s.status.phase == status_pb2.RESOURCE_PHASE_AVAILABLE,
            interval=interval,
            timeout=timeout,
        )

    async def disable_service(self, req: project_pb2.DisableServiceRequest) -> None:
        await self._svc.disable_service(req)

    async def list_enabled_services(
        self, req: project_pb2.ListEnabledServicesRequest
    ) -> list[project_pb2.EnabledService]:
        res = await self._svc.list_enabled_services(req)
        return list(res.enabled_services)

    async def list_available_services(
        self, req: project_pb2.ListAvailableServicesRequest
    ) -> list[project_pb2.AvailableService]:
        res = await self._svc.list_available_services(req)
        return list(res.services)
