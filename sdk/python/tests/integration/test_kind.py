"""Integration test against the Kind dev stack (ADR-0152 Phase 6).

    MINERVA_SDK_IT=1 uv run pytest tests/integration

Needs the port-forwards from `deploy/dev/cluster/stack.sh forward` (8000, 4444) and a CLI login for
the `kind` profile (`minerva auth login --profile kind`; override with MINERVA_SDK_IT_PROFILE). Skipped
without MINERVA_SDK_IT.
"""

import os

import pytest
from connectrpc.code import Code
from connectrpc.errors import ConnectError
from kind_profile import load_profile

from minerva_paas import Client
from minerva_paas.auth import Resolver, Store
from minerva_paas.gen.paas.application.v1.application_pb2 import ListApplicationsRequest
from minerva_paas.gen.paas.project.v1.project_connect import ProjectServiceClient
from minerva_paas.gen.paas.project.v1.project_pb2 import (
    GetProjectRequest,
    ListEnvironmentsRequest,
    ListProjectsRequest,
)
from minerva_paas.services import ApplicationClient, ProjectClient

pytestmark = pytest.mark.skipif(os.environ.get("MINERVA_SDK_IT") != "1", reason="set MINERVA_SDK_IT=1")

PROFILE = os.environ.get("MINERVA_SDK_IT_PROFILE", "kind")
CFG = load_profile(PROFILE) if os.environ.get("MINERVA_SDK_IT") == "1" else None
ENDPOINT = CFG.endpoint if CFG else ""


def user_client() -> Client:
    assert CFG is not None
    resolver = Resolver(
        store=Store(), profile=PROFILE, token_url=CFG.token_url, device_flow_client_id=CFG.client_id
    )
    return Client(ENDPOINT, token_source=resolver)


async def test_resolves_saved_user_token_and_lists_projects_with_paging() -> None:
    async with user_client() as c:
        ids = [p.project_id async for p in ProjectClient(c).list_projects(ListProjectsRequest(page_size=1))]

    assert len(ids) > 0
    assert len(set(ids)) == len(ids)


async def test_reads_a_project_its_environments_and_their_applications() -> None:
    async with user_client() as c:
        projects, apps = ProjectClient(c), ApplicationClient(c)
        first = await anext(projects.list_projects(ListProjectsRequest(page_size=1)))
        project = await projects.get_project(GetProjectRequest(project_id=first.project_id))
        envs = [
            e async for e in projects.list_environments(ListEnvironmentsRequest(project_id=first.project_id))
        ]
        for e in envs:
            req = ListApplicationsRequest(project_id=first.project_id, environment_id=e.environment_id)
            async for a in apps.list_applications(req):
                assert a.application_id != ""

    assert project.project_id == first.project_id


async def test_rejected_bearer_token_maps_to_unauthenticated() -> None:
    async with Client(ENDPOINT, token="not-a-valid-token") as c:
        with pytest.raises(ConnectError) as e:
            await c.service(ProjectServiceClient).get_project(GetProjectRequest(project_id="unused"))
    assert e.value.code == Code.UNAUTHENTICATED


async def test_missing_token_maps_to_unauthenticated() -> None:
    async with Client(ENDPOINT) as c:
        with pytest.raises(ConnectError) as e:
            await c.service(ProjectServiceClient).get_project(GetProjectRequest(project_id="unused"))
    assert e.value.code == Code.UNAUTHENTICATED
