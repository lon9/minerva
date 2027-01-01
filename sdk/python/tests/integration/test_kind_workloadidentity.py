"""Workload Identity against the Kind dev stack (ADR-0152 Phase 6).

    MINERVA_SDK_IT=1 uv run pytest tests/integration/test_kind_workloadidentity.py

Deploys a Node Function, binds its ServiceAccount to a read-only Role, takes the projected token out of
the running Pod with kubectl and runs the SDK's WorkloadIdentity on the host against the real IAM and
Gateway. A Secret is refused until secret.accessor is granted (ADR-0153).
The SDK itself does not run inside the Pod: the SDK is not published and an inline source is
capped at 64KB (services/build/validation_inline.go).
"""

import asyncio
import os
import subprocess
import time
from collections.abc import Awaitable, Callable
from pathlib import Path

import pytest
from connectrpc.code import Code
from connectrpc.errors import ConnectError
from kind_profile import load_profile

from minerva_paas import Client
from minerva_paas.auth import Resolver, Store, WorkloadIdentity
from minerva_paas.gen.paas.common.v1 import status_pb2
from minerva_paas.gen.paas.function.v1 import function_pb2
from minerva_paas.gen.paas.iam.v1 import common_pb2, iam_admin_pb2
from minerva_paas.gen.paas.organization.v1 import organization_pb2
from minerva_paas.gen.paas.project.v1 import project_pb2
from minerva_paas.gen.paas.secret.v1 import secret_pb2
from minerva_paas.services import (
    FunctionClient,
    IamClient,
    OrganizationClient,
    ProjectClient,
    SecretClient,
)

ENABLED = os.environ.get("MINERVA_SDK_IT") == "1"
pytestmark = pytest.mark.skipif(not ENABLED, reason="set MINERVA_SDK_IT=1")

PROFILE = os.environ.get("MINERVA_SDK_IT_PROFILE", "kind")
KUBE_CONTEXT = os.environ.get("MINERVA_SDK_IT_KUBE_CONTEXT", "kind-minerva-dev")
TOKEN_PATH = "/var/run/secrets/minerva/workload-identity/token"
POLL_SECONDS = 3.0
PACKAGE_JSON = (
    '{"name":"hello","version":"1.0.0","dependencies":{"@google-cloud/functions-framework":"^3.4.0"}}'
)
INDEX_JS = "require('@google-cloud/functions-framework').http('hello', (q, r) => r.send('ok'));\n"


async def eventually[T](what: str, limit: float, fn: Callable[[], Awaitable[T | None]]) -> T:
    deadline = time.monotonic() + limit
    while True:
        try:
            v = await fn()
        except Exception:
            if time.monotonic() > deadline:
                raise
            v = None
        if v is not None:
            return v
        if time.monotonic() > deadline:
            raise TimeoutError(f"timed out waiting for {what}")
        await asyncio.sleep(POLL_SECONDS)


def kubectl(namespace: str, *args: str) -> str:
    cmd = ["kubectl", "--context", KUBE_CONTEXT, "-n", namespace, *args]
    return subprocess.run(cmd, check=True, capture_output=True, text=True).stdout


async def test_exchanges_projected_token_of_deployed_function(tmp_path: Path) -> None:
    cfg = load_profile(PROFILE)
    resolver = Resolver(
        store=Store(), profile=PROFILE, token_url=cfg.token_url, device_flow_client_id=cfg.client_id
    )
    project_id = ""
    async with Client(cfg.endpoint, token_source=resolver) as user:
        projects, functions, iam = ProjectClient(user), FunctionClient(user), IamClient(user)
        try:
            # Arrange: Project, Environment, Function and its inline Node source.
            org = await anext(
                OrganizationClient(user).list_organizations(organization_pb2.ListOrganizationsRequest())
            )
            project = await projects.create_project(
                project_pb2.CreateProjectRequest(
                    name=f"sdk-py-wi-{int(time.time()) % 1_000_000}", organization_id=org.organization_id
                )
            )
            project_id = project.project_id
            for name in ("registry", "build", "function", "secret"):
                await projects.enable_service(
                    project_pb2.EnableServiceRequest(project_id=project_id, service_name=name)
                )
            environment_id = (
                await projects.create_environment(
                    project_pb2.CreateEnvironmentRequest(project_id=project_id, name="dev")
                )
            ).environment_id

            async def create_function() -> function_pb2.Function | None:
                try:
                    return await functions.create_function(
                        function_pb2.CreateFunctionRequest(
                            project_id=project_id,
                            environment_id=environment_id,
                            name="hello",
                            settings=function_pb2.FunctionSettings(
                                display_name="hello", invocation_auth=function_pb2.FUNCTION_AUTH_PUBLIC
                            ),
                        )
                    )
                except ConnectError as e:
                    if e.code == Code.FAILED_PRECONDITION:
                        return None
                    raise

            fn = await eventually("function to be creatable", 120, create_function)
            await functions.deploy_function(
                function_pb2.DeployFunctionRequest(
                    project_id=project_id,
                    environment_id=environment_id,
                    function_id=fn.function_id,
                    entry_point="hello",
                    runtime="nodejs",
                    source={
                        "inline": {
                            "files": [
                                {
                                    "path": "package.json",
                                    "content": PACKAGE_JSON,
                                },
                                {
                                    "path": "index.js",
                                    "content": INDEX_JS,
                                },
                            ]
                        }
                    },
                )
            )

            # Arrange: the Function's ServiceAccount may read this Project and nothing else.
            sa = (
                await iam.create_service_account(
                    iam_admin_pb2.CreateServiceAccountRequest(
                        project_id=project_id, name="wi-reader", skip_client_credentials=True
                    )
                )
            ).service_account
            await iam.create_workload_identity_binding(
                iam_admin_pb2.CreateWorkloadIdentityBindingRequest(
                    project_id=project_id,
                    service_account_id=sa.service_account_id,
                    environment_id=environment_id,
                    function_id=fn.function_id,
                )
            )
            role = await iam.create_custom_role(
                iam_admin_pb2.CreateCustomRoleRequest(
                    project_id=project_id, name="project-reader", permission_keys=["project.projects.read"]
                )
            )
            await iam.create_role_binding(
                iam_admin_pb2.CreateRoleBindingRequest(
                    project_id=project_id,
                    role_id=role.role_id,
                    principal=common_pb2.Principal(
                        principal_type=common_pb2.PRINCIPAL_TYPE_SERVICE_ACCOUNT,
                        principal_id=sa.service_account_id,
                    ),
                )
            )

            secrets = SecretClient(user)

            async def create_secret() -> secret_pb2.Secret | None:
                try:
                    return await secrets.create_secret(
                        secret_pb2.CreateSecretRequest(project_id=project_id, name="wi-key")
                    )
                except ConnectError as e:
                    if e.code == Code.FAILED_PRECONDITION:
                        return None
                    raise

            secret = await eventually("the secret service to be enabled", 120, create_secret)
            await secrets.add_secret_version(
                secret_pb2.AddSecretVersionRequest(
                    project_id=project_id, secret_id=secret.secret_id, data=b"s3cret"
                )
            )

            async def version_ready() -> bool | None:
                async for v in functions.list_function_versions(
                    function_pb2.ListFunctionVersionsRequest(
                        project_id=project_id, environment_id=environment_id, function_id=fn.function_id
                    )
                ):
                    if v.status.phase == status_pb2.RESOURCE_PHASE_FAILED:
                        raise RuntimeError("the Build of the Function failed")
                    return True if v.status.phase == status_pb2.RESOURCE_PHASE_AVAILABLE else None
                return None

            await eventually("the Function version to be ready", 600, version_ready)

            # Act: take the projected token out of the Pod and exchange it with the SDK.
            namespace = f"env-{environment_id}"

            async def projected_token() -> str | None:
                pod = await asyncio.to_thread(
                    kubectl,
                    namespace,
                    "get",
                    "pods",
                    "-l",
                    f"paas.dev/workload-id={fn.function_id}",
                    "-o",
                    "jsonpath={.items[0].metadata.name}",
                )
                if not pod.strip():
                    return None
                out = await asyncio.to_thread(
                    kubectl, namespace, "exec", pod.strip(), "-c", "app", "--", "cat", TOKEN_PATH
                )
                return out.strip() or None

            token = await eventually("a Function Pod with the projected token", 180, projected_token)
            token_file = tmp_path / "token"
            token_file.write_text(token)
            token_file.chmod(0o600)
            async with Client(cfg.endpoint, token_source=WorkloadIdentity(cfg.endpoint, token_file)) as wi:
                wi_projects = ProjectClient(wi)
                got = await wi_projects.get_project(project_pb2.GetProjectRequest(project_id=project_id))
                visible = [
                    p.project_id async for p in wi_projects.list_projects(project_pb2.ListProjectsRequest())
                ]

                wi_secrets = SecretClient(wi, cache_ttl=0)
                access = secret_pb2.AccessSecretVersionRequest(project_id=project_id, secret_name="wi-key")
                with pytest.raises(ConnectError) as refused:
                    await wi_secrets.access_secret_version(access)
                assert refused.value.code == Code.PERMISSION_DENIED
                accessor = [
                    r.role_id
                    async for r in iam.list_roles(iam_admin_pb2.ListRolesRequest(project_id=project_id))
                    if r.name == "secret.accessor"
                ]
                await iam.create_role_binding(
                    iam_admin_pb2.CreateRoleBindingRequest(
                        project_id=project_id,
                        role_id=accessor[0],
                        principal=common_pb2.Principal(
                            principal_type=common_pb2.PRINCIPAL_TYPE_SERVICE_ACCOUNT,
                            principal_id=sa.service_account_id,
                        ),
                    )
                )

                async def granted() -> bytes | None:
                    try:
                        return (await wi_secrets.access_secret_version(access)).data
                    except ConnectError as e:
                        if e.code == Code.PERMISSION_DENIED:
                            return None
                        raise

                value = await eventually("the accessor grant to apply", 120, granted)

            # Assert: it acts as the bound ServiceAccount, and sees no other Project.
            assert value == b"s3cret"
            assert got.project_id == project_id
            assert all(i == project_id for i in visible)
        finally:
            if project_id:
                try:
                    await projects.delete_project(project_pb2.DeleteProjectRequest(project_id=project_id))
                except ConnectError:
                    pass
