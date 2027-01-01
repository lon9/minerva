"""Service wrappers against in-memory stubs of the generated clients (transport is covered in test_client)."""

from __future__ import annotations

import inspect
import types
import typing
from collections.abc import AsyncIterator, Callable
from typing import Any, cast

import pytest
from connectrpc.code import Code
from connectrpc.errors import ConnectError

import minerva_paas.gen.paas.ai.v1.ai_connect as ai_connect
import minerva_paas.gen.paas.ai.v1.ai_pb2 as ai_pb2
import minerva_paas.services as services
from minerva_paas import Client
from minerva_paas.gen.paas.application.v1 import application_pb2, job_pb2
from minerva_paas.gen.paas.build.v1 import build_pb2
from minerva_paas.gen.paas.common.v1.status_pb2 import ResourcePhase, ResourceStatus
from minerva_paas.gen.paas.database.v1 import database_pb2
from minerva_paas.gen.paas.function.v1 import function_pb2
from minerva_paas.gen.paas.iam.v1 import iam_authz_pb2
from minerva_paas.gen.paas.kv.v1 import kv_pb2
from minerva_paas.gen.paas.project.v1 import project_pb2
from minerva_paas.gen.paas.pubsub.v1 import pubsub_pb2
from minerva_paas.gen.paas.release.v1 import release_pb2
from minerva_paas.gen.paas.workspace.v1 import workspace_pb2
from minerva_paas.services import (
    ApplicationClient,
    BuildClient,
    DatabaseClient,
    FunctionClient,
    IamClient,
    KvClient,
    ProjectClient,
    PubSubClient,
    ReleaseClient,
    RetryOptions,
    WorkspaceClient,
)

Handler = Callable[[Any], Any]


class Stub:
    """Stands in for a generated ``XxxServiceClient``: each RPC answers empty unless overridden."""

    def __init__(self, cls: type) -> None:
        self._cls = cls
        self.calls: list[tuple[str, Any]] = []
        self.options: list[dict[str, Any]] = []
        self.handlers: dict[str, Handler] = {}

    def __getattr__(self, name: str) -> Any:
        method = getattr(self._cls, name)
        ret = typing.get_type_hints(method)["return"]
        if typing.get_origin(ret) is AsyncIterator:
            return self._stream(name, typing.get_args(ret)[0])
        return self._unary(name, ret)

    def _unary(self, name: str, ret: type) -> Callable[[Any], Any]:
        async def call(req: Any, **options: Any) -> Any:
            self.calls.append((name, req))
            self.options.append(options)
            handler = self.handlers.get(name)
            return handler(req) if handler else ret()

        return call

    def _stream(self, name: str, item: type) -> Callable[[Any], AsyncIterator[Any]]:
        async def call(req: Any) -> AsyncIterator[Any]:
            self.calls.append((name, req))
            yield item()

        return call


class FakeClient:
    def __init__(self) -> None:
        self.stubs: dict[type, Stub] = {}

    def service(self, cls: type) -> Stub:
        return self.stubs.setdefault(cls, Stub(cls))


def make[W](wrapper: type[W], **kwargs: Any) -> tuple[W, FakeClient]:
    fake = FakeClient()
    return wrapper(cast(Client, fake), **kwargs), fake  # type: ignore[call-arg]


def stub_of(fake: FakeClient, index: int = 0) -> Stub:
    return list(fake.stubs.values())[index]


WRAPPERS = [getattr(services, n) for n in services.__all__ if n.endswith("Client")]
# Methods that need more than a request; they are exercised by the tests below.
SPECIAL = {
    "wait_function_version",
    "wait_database",
    "wait_kv_store",
    "wait_build",
    "wait_application",
    "wait_job",
    "wait_release",
    "wait_workspace",
    "wait_service_active",
    "wait_volume",
    "wait_environment",
    "wait_bucket",
    "wait_topic",
    "wait_subscription",
    "wait_custom_domain",
    "wait_backup",
    "wait_volume_deleted",
    "wait_database_deleted",
    "wait_kv_store_deleted",
    "wait_topic_deleted",
    "wait_subscription_deleted",
    "follow_build_logs",
    "analyze_failure",
    "design_architecture",
}


def public_methods(wrapper: type) -> list[str]:
    return [
        n
        for n, _ in inspect.getmembers(wrapper, inspect.isfunction)
        if not n.startswith("_") and n not in SPECIAL
    ]


async def drain(result: Any) -> None:
    if inspect.isasyncgen(result) or hasattr(result, "__aiter__"):
        async for _ in result:
            pass
    elif inspect.isawaitable(result):
        await result


@pytest.mark.parametrize("wrapper", WRAPPERS, ids=lambda w: w.__name__)
async def test_every_method_reaches_its_rpc(wrapper: type) -> None:
    # Arrange
    obj: Any
    obj, fake = make(wrapper)
    for name in public_methods(wrapper):
        hints = typing.get_type_hints(getattr(wrapper, name))
        params = inspect.signature(getattr(wrapper, name)).parameters
        # An optional request (``Req | None``) is left out to exercise its default.
        args = [hints[p]() for p in params if p == "req" and not isinstance(hints[p], types.UnionType)]
        before = sum(len(s.calls) for s in fake.stubs.values())

        # Act
        await drain(getattr(obj, name)(*args))

        # Assert
        assert sum(len(s.calls) for s in fake.stubs.values()) > before, (
            f"{wrapper.__name__}.{name} made no RPC"
        )


async def test_list_follows_page_tokens_without_touching_the_callers_request() -> None:
    # Arrange
    projects, fake = make(ProjectClient)
    seen: list[str] = []

    def page(req: project_pb2.ListProjectsRequest) -> project_pb2.ListProjectsResponse:
        seen.append(req.page_token)
        if req.page_token == "":
            return project_pb2.ListProjectsResponse(
                projects=[project_pb2.Project(project_id="a")], next_page_token="t1"
            )
        return project_pb2.ListProjectsResponse(projects=[project_pb2.Project(project_id="b")])

    req = project_pb2.ListProjectsRequest(page_size=1)
    stub_of(fake).handlers["list_projects"] = page

    # Act
    ids = [p.project_id async for p in projects.list_projects(req)]

    # Assert
    assert ids == ["a", "b"]
    assert seen == ["", "t1"]
    assert req.page_token == ""
    assert req.page_size == 1


async def test_list_request_may_be_omitted_where_the_proto_has_no_required_field() -> None:
    projects, _ = make(ProjectClient)

    assert [p async for p in projects.list_projects()] == []


async def test_create_retries_while_unavailable_then_succeeds() -> None:
    # Arrange
    apps, fake = make(ApplicationClient, create_retry=RetryOptions(attempts=3, backoff=0.0))
    attempts = 0

    def create(_: Any) -> application_pb2.Application:
        nonlocal attempts
        attempts += 1
        if attempts < 3:
            raise ConnectError(Code.UNAVAILABLE, "namespace not ready")
        return application_pb2.Application(application_id="app")

    stub_of(fake).handlers["create_application"] = create

    # Act
    app = await apps.create_application(application_pb2.CreateApplicationRequest())

    # Assert
    assert app.application_id == "app"
    assert attempts == 3


@pytest.mark.parametrize(("code", "expected_attempts"), [(Code.UNAVAILABLE, 2), (Code.PERMISSION_DENIED, 1)])
async def test_create_gives_up_after_the_attempts_or_on_other_errors(
    code: Code, expected_attempts: int
) -> None:
    apps, fake = make(ApplicationClient, create_retry=RetryOptions(attempts=2, backoff=0.0))
    attempts = 0

    def create(_: Any) -> application_pb2.Application:
        nonlocal attempts
        attempts += 1
        raise ConnectError(code, "no")

    stub_of(fake).handlers["create_application"] = create

    with pytest.raises(ConnectError) as e:
        await apps.create_application(application_pb2.CreateApplicationRequest())

    assert e.value.code == code
    assert attempts == expected_attempts


async def test_unwrapped_responses_return_the_inner_value() -> None:
    pubsub, fake = make(PubSubClient)
    stub_of(fake).handlers["publish_message"] = lambda _: pubsub_pb2.PublishMessageResponse(sequence=7)

    assert await pubsub.publish_message(pubsub_pb2.PublishMessageRequest()) == 7


async def test_check_permission_returns_the_flag_and_detail_the_message() -> None:
    iam, fake = make(IamClient)
    authz = next(s for c, s in fake.stubs.items() if "Authz" in c.__name__)
    authz.handlers["check_permission"] = lambda _: iam_authz_pb2.CheckPermissionResponse(allowed=True)
    authz.handlers["check_permissions"] = lambda _: iam_authz_pb2.CheckPermissionsResponse(
        allowed={"a": True}
    )

    assert await iam.check_permission(iam_authz_pb2.CheckPermissionRequest()) is True
    assert (await iam.check_permission_detail(iam_authz_pb2.CheckPermissionRequest())).allowed is True
    assert await iam.check_permissions(iam_authz_pb2.CheckPermissionsRequest()) == {"a": True}


def status(phase: ResourcePhase, reason: str = "") -> ResourceStatus:
    return ResourceStatus(phase=phase, reason=reason)


async def test_wait_kv_store_returns_the_settled_store() -> None:
    kvs, fake = make(KvClient)
    phases = iter([ResourcePhase.RESOURCE_PHASE_IN_PROGRESS, ResourcePhase.RESOURCE_PHASE_AVAILABLE])
    stub_of(fake).handlers["get_k_v_store"] = lambda _: kv_pb2.KVStore(
        status=kv_pb2.KVStatus(phase=next(phases))
    )

    kv = await kvs.wait_kv_store(kv_pb2.GetKVStoreRequest(), interval=0.001, timeout=5)

    assert kv.status.phase == ResourcePhase.RESOURCE_PHASE_AVAILABLE


async def test_wait_workspace_returns_the_settled_workspace() -> None:
    workspaces, fake = make(WorkspaceClient)
    phases = iter([ResourcePhase.RESOURCE_PHASE_IN_PROGRESS, ResourcePhase.RESOURCE_PHASE_AVAILABLE])
    stub_of(fake).handlers["get_workspace"] = lambda _: workspace_pb2.Workspace(status=status(next(phases)))

    ws = await workspaces.wait_workspace(workspace_pb2.GetWorkspaceRequest(), interval=0.001, timeout=5)

    assert ws.status.phase == ResourcePhase.RESOURCE_PHASE_AVAILABLE


async def test_wait_database_returns_the_settled_database() -> None:
    dbs, fake = make(DatabaseClient)
    phases = iter([ResourcePhase.RESOURCE_PHASE_IN_PROGRESS, ResourcePhase.RESOURCE_PHASE_AVAILABLE])
    stub_of(fake).handlers["get_database"] = lambda _: database_pb2.Database(
        status=database_pb2.DatabaseStatus(phase=next(phases))
    )

    db = await dbs.wait_database(database_pb2.GetDatabaseRequest(), interval=0.001, timeout=5)

    assert db.status.phase == ResourcePhase.RESOURCE_PHASE_AVAILABLE


async def test_wait_build_returns_a_failed_build_instead_of_raising() -> None:
    builds, fake = make(BuildClient)
    stub_of(fake).handlers["get_build"] = lambda _: build_pb2.Build(
        status=status(ResourcePhase.RESOURCE_PHASE_FAILED)
    )

    build = await builds.wait_build(build_pb2.GetBuildRequest(), interval=0.001, timeout=5)

    assert build.status.phase == ResourcePhase.RESOURCE_PHASE_FAILED


async def test_wait_application_and_job_return_once_settled() -> None:
    apps, fake = make(ApplicationClient)
    for stub in fake.stubs.values():
        stub.handlers["get_application"] = lambda _: application_pb2.Application(
            status=status(ResourcePhase.RESOURCE_PHASE_STOPPED, "NoActiveRelease")
        )
        stub.handlers["get_job"] = lambda _: job_pb2.Job(
            status=status(ResourcePhase.RESOURCE_PHASE_AVAILABLE)
        )

    app = await apps.wait_application(application_pb2.GetApplicationRequest(), interval=0.001, timeout=5)
    job = await apps.wait_job(job_pb2.GetJobRequest(), interval=0.001, timeout=5)

    assert app.status.phase == ResourcePhase.RESOURCE_PHASE_STOPPED
    assert job.status.phase == ResourcePhase.RESOURCE_PHASE_AVAILABLE


async def test_wait_job_returns_on_a_reason_only_the_user_can_fix() -> None:
    apps, fake = make(ApplicationClient)
    for stub in fake.stubs.values():
        stub.handlers["get_job"] = lambda _: job_pb2.Job(
            status=status(ResourcePhase.RESOURCE_PHASE_IN_PROGRESS, "ConfigNotFound")
        )

    job = await apps.wait_job(job_pb2.GetJobRequest(), interval=0.001, timeout=5)

    assert job.status.reason == "ConfigNotFound"


async def test_wait_release_also_returns_when_blocked_on_the_user() -> None:
    releases, fake = make(ReleaseClient)
    stub_of(fake).handlers["get_release"] = lambda _: release_pb2.Release(
        status=status(ResourcePhase.RESOURCE_PHASE_IN_PROGRESS, "ImagePullFailed")
    )

    rel = await releases.wait_release(release_pb2.GetReleaseRequest(), interval=0.001, timeout=5)

    assert rel.status.reason == "ImagePullFailed"


async def test_wait_function_version_keeps_waiting_until_the_build_made_it() -> None:
    fns, fake = make(FunctionClient)
    polls = 0

    def versions(_: Any) -> function_pb2.ListFunctionVersionsResponse:
        nonlocal polls
        polls += 1
        if polls == 1:
            return function_pb2.ListFunctionVersionsResponse()
        return function_pb2.ListFunctionVersionsResponse(
            versions=[
                function_pb2.FunctionVersion(
                    build_id="other", status=status(ResourcePhase.RESOURCE_PHASE_AVAILABLE)
                ),
                function_pb2.FunctionVersion(
                    build_id="b1", status=status(ResourcePhase.RESOURCE_PHASE_AVAILABLE)
                ),
            ]
        )

    stub_of(fake).handlers["list_function_versions"] = versions

    v = await fns.wait_function_version(
        function_pb2.ListFunctionVersionsRequest(), "b1", interval=0.001, timeout=5
    )

    assert v is not None
    assert v.build_id == "b1"
    assert polls == 2


async def test_follow_build_logs_yields_the_text_of_each_chunk() -> None:
    builds, fake = make(BuildClient)

    chunks = [c async for c in builds.follow_build_logs(build_pb2.FollowBuildLogsRequest())]

    assert chunks == [""]
    assert stub_of(fake).calls[0][0] == "follow_build_logs"


async def test_analyze_failure_waits_for_the_started_run() -> None:
    # Arrange
    obj, fake = make(services.AiClient)
    stub = fake.service(ai_connect.AiServiceClient)
    running = ai_pb2.AiRun(ai_run_id="r1", status={"phase": ResourcePhase.RESOURCE_PHASE_IN_PROGRESS})
    done = ai_pb2.AiRun(
        ai_run_id="r1", status={"phase": ResourcePhase.RESOURCE_PHASE_AVAILABLE}, analysis={"summary": "s"}
    )
    stub.handlers["analyze_failure"] = lambda _: running
    stub.handlers["get_ai_run"] = lambda _: done

    # Act
    got = await obj.analyze_failure(ai_pb2.AnalyzeFailureRequest(project_id="p"), interval=0.01)

    # Assert
    assert got.summary == "s"
    assert stub.calls[-1][1].ai_run_id == "r1"


async def test_a_failed_run_raises_the_code_its_reason_names() -> None:
    obj, fake = make(services.AiClient)
    stub = fake.service(ai_connect.AiServiceClient)
    stub.handlers["design_architecture"] = lambda _: ai_pb2.AiRun(
        status={
            "phase": ResourcePhase.RESOURCE_PHASE_FAILED,
            "reason": "ResourceExhausted",
            "message": "limit",
        }
    )

    with pytest.raises(ConnectError) as err:
        await obj.design_architecture(ai_pb2.DesignArchitectureRequest(project_id="p"))

    assert err.value.code == Code.RESOURCE_EXHAUSTED


async def test_a_call_that_runs_in_the_pod_gets_a_deadline_past_the_command_limit() -> None:
    # Arrange
    workspaces, fake = make(services.WorkspaceClient)

    # Act
    await workspaces.exec_command(workspace_pb2.ExecCommandRequest(timeout_seconds=45))
    await workspaces.exec_command(workspace_pb2.ExecCommandRequest())
    await workspaces.write_file(workspace_pb2.WriteFileRequest())
    await workspaces.read_file(workspace_pb2.ReadFileRequest())

    # Assert
    assert [o["timeout_ms"] for o in stub_of(fake).options] == [60_000, 45_000, 60_000, 60_000]


async def test_get_exec_deadline_follows_its_wait() -> None:
    # Arrange
    workspaces, fake = make(services.WorkspaceClient)

    # Act
    await workspaces.get_exec(workspace_pb2.GetExecRequest(wait_seconds=30))
    await workspaces.get_exec(workspace_pb2.GetExecRequest())

    # Assert
    assert [o["timeout_ms"] for o in stub_of(fake).options] == [45_000, 15_000]


async def test_wait_service_active_reads_the_status_until_available() -> None:
    # Arrange
    projects, fake = make(ProjectClient)
    phases = [
        ResourcePhase.RESOURCE_PHASE_IN_PROGRESS,
        ResourcePhase.RESOURCE_PHASE_AVAILABLE,
    ]

    def page(req: project_pb2.ListEnabledServicesRequest) -> project_pb2.ListEnabledServicesResponse:
        return project_pb2.ListEnabledServicesResponse(
            enabled_services=[project_pb2.EnabledService(service_name="kv", status={"phase": phases.pop(0)})]
        )

    stub_of(fake).handlers["list_enabled_services"] = page

    # Act
    got = await projects.wait_service_active(
        project_pb2.EnableServiceRequest(project_id="p", service_name="kv"), interval=0.001
    )

    # Assert
    assert got.status.phase == ResourcePhase.RESOURCE_PHASE_AVAILABLE
