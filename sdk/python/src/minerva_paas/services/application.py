"""1:1 wrapper over Application.

Written once from sdk/typescript/src/services/application.ts; requests and responses are the protobuf
messages of the generated clients under gen/paas/."""

from __future__ import annotations

from collections.abc import AsyncGenerator

import minerva_paas.gen.paas.application.v1.application_connect as application_connect
import minerva_paas.gen.paas.application.v1.application_pb2 as application_pb2
import minerva_paas.gen.paas.application.v1.git_credential_connect as git_credential_connect
import minerva_paas.gen.paas.application.v1.git_credential_pb2 as git_credential_pb2
import minerva_paas.gen.paas.application.v1.github_app_connect as github_app_connect
import minerva_paas.gen.paas.application.v1.github_app_pb2 as github_app_pb2
import minerva_paas.gen.paas.application.v1.job_connect as job_connect
import minerva_paas.gen.paas.application.v1.job_pb2 as job_pb2
import minerva_paas.gen.paas.application.v1.volume_connect as volume_connect
import minerva_paas.gen.paas.application.v1.volume_pb2 as volume_pb2

from ..client import Client
from ..poll import poll_until, poll_until_gone
from ..status import is_blocked, is_settled
from .util import DEFAULT_CREATE_RETRY, RetryOptions, list_all, retry_unavailable

# Reasons that leave a Job in progress until the user changes something.
_JOB_STUCK_REASONS = frozenset({"ConfigNotFound", "ImageUnavailable"})


class ApplicationClient:
    """1:1 wrapper over Application (request and response are the generated protobuf messages)."""

    def __init__(self, client: Client, *, create_retry: RetryOptions = DEFAULT_CREATE_RETRY) -> None:
        self._retry = create_retry
        self._apps = client.service(application_connect.ApplicationServiceClient)
        self._jobs = client.service(job_connect.JobServiceClient)
        self._volumes = client.service(volume_connect.VolumeServiceClient)
        self._creds = client.service(git_credential_connect.GitCredentialServiceClient)
        self._github = client.service(github_app_connect.GitHubAppServiceClient)

    async def create_application(
        self, req: application_pb2.CreateApplicationRequest
    ) -> application_pb2.Application:
        return await retry_unavailable(lambda: self._apps.create_application(req), self._retry)

    async def get_application(
        self, req: application_pb2.GetApplicationRequest
    ) -> application_pb2.Application:
        return await self._apps.get_application(req)

    async def wait_application(
        self,
        req: application_pb2.GetApplicationRequest,
        *,
        interval: float | None = None,
        timeout: float | None = None,  # noqa: ASYNC109
    ) -> application_pb2.Application:
        """Waits until the Application settles (Stopped without an active Release) or is blocked."""
        return await poll_until(
            lambda: self.get_application(req),
            lambda a: is_settled(a.status) or is_blocked(a.status),
            interval=interval,
            timeout=timeout,
        )

    def list_applications(
        self, req: application_pb2.ListApplicationsRequest
    ) -> AsyncGenerator[application_pb2.Application, None]:
        return list_all(
            req, self._apps.list_applications, lambda res: res.applications, lambda res: res.next_page_token
        )

    async def update_application(
        self, req: application_pb2.UpdateApplicationRequest
    ) -> application_pb2.Application:
        return await self._apps.update_application(req)

    async def suspend_application(
        self, req: application_pb2.SuspendApplicationRequest
    ) -> application_pb2.Application:
        return await self._apps.suspend_application(req)

    async def resume_application(
        self, req: application_pb2.ResumeApplicationRequest
    ) -> application_pb2.Application:
        return await self._apps.resume_application(req)

    async def delete_application(self, req: application_pb2.DeleteApplicationRequest) -> None:
        await self._apps.delete_application(req)

    async def rotate_webhook_secret(
        self, req: application_pb2.RotateWebhookSecretRequest
    ) -> application_pb2.RotateWebhookSecretResponse:
        return await self._apps.rotate_webhook_secret(req)

    async def set_auto_activate(self, req: application_pb2.SetAutoActivateRequest) -> bool:
        res = await self._apps.set_auto_activate(req)
        return res.auto_activate

    async def get_auto_activate(self, req: application_pb2.GetAutoActivateRequest) -> bool:
        res = await self._apps.get_auto_activate(req)
        return res.auto_activate

    async def create_job(self, req: job_pb2.CreateJobRequest) -> job_pb2.Job:
        return await retry_unavailable(lambda: self._jobs.create_job(req), self._retry)

    async def get_job(self, req: job_pb2.GetJobRequest) -> job_pb2.Job:
        return await self._jobs.get_job(req)

    async def wait_job(
        self,
        req: job_pb2.GetJobRequest,
        *,
        interval: float | None = None,
        timeout: float | None = None,  # noqa: ASYNC109
    ) -> job_pb2.Job:
        """Waits until the Job settles or is blocked on the user."""
        return await poll_until(
            lambda: self.get_job(req),
            lambda j: is_settled(j.status) or is_blocked(j.status) or j.status.reason in _JOB_STUCK_REASONS,
            interval=interval,
            timeout=timeout,
        )

    def list_jobs(self, req: job_pb2.ListJobsRequest) -> AsyncGenerator[job_pb2.Job, None]:
        return list_all(req, self._jobs.list_jobs, lambda res: res.jobs, lambda res: res.next_page_token)

    async def update_job(self, req: job_pb2.UpdateJobRequest) -> job_pb2.Job:
        return await self._jobs.update_job(req)

    async def delete_job(self, req: job_pb2.DeleteJobRequest) -> None:
        await self._jobs.delete_job(req)

    async def run_job(self, req: job_pb2.RunJobRequest) -> str:
        res = await self._jobs.run_job(req)
        return res.run_name

    async def list_job_runs(self, req: job_pb2.ListJobRunsRequest) -> list[job_pb2.JobRun]:
        res = await self._jobs.list_job_runs(req)
        return list(res.runs)

    async def create_volume(self, req: volume_pb2.CreateVolumeRequest) -> volume_pb2.Volume:
        return await retry_unavailable(lambda: self._volumes.create_volume(req), self._retry)

    async def get_volume(self, req: volume_pb2.GetVolumeRequest) -> volume_pb2.Volume:
        return await self._volumes.get_volume(req)

    async def wait_volume(
        self,
        req: volume_pb2.GetVolumeRequest,
        *,
        interval: float | None = None,
        timeout: float | None = None,  # noqa: ASYNC109
    ) -> volume_pb2.Volume:
        """Waits until the Volume settles, is blocked, or waits for its first mount."""
        return await poll_until(
            lambda: self.get_volume(req),
            lambda r: (
                is_settled(r.status) or is_blocked(r.status) or r.status.reason == "WaitingForFirstConsumer"
            ),
            interval=interval,
            timeout=timeout,
        )

    async def wait_volume_deleted(
        self,
        req: volume_pb2.GetVolumeRequest,
        *,
        interval: float | None = None,
        timeout: float | None = None,  # noqa: ASYNC109
    ) -> None:
        """Waits until it is gone; fails when the deletion is blocked."""
        await poll_until_gone(lambda: self.get_volume(req), interval=interval, timeout=timeout)

    def list_volumes(self, req: volume_pb2.ListVolumesRequest) -> AsyncGenerator[volume_pb2.Volume, None]:
        return list_all(
            req, self._volumes.list_volumes, lambda res: res.volumes, lambda res: res.next_page_token
        )

    async def update_volume(self, req: volume_pb2.UpdateVolumeRequest) -> volume_pb2.Volume:
        return await self._volumes.update_volume(req)

    async def delete_volume(self, req: volume_pb2.DeleteVolumeRequest) -> None:
        await self._volumes.delete_volume(req)

    async def create_git_credential(
        self, req: git_credential_pb2.CreateGitCredentialRequest
    ) -> git_credential_pb2.GitCredential:
        return await retry_unavailable(lambda: self._creds.create_git_credential(req), self._retry)

    async def get_git_credential(
        self, req: git_credential_pb2.GetGitCredentialRequest
    ) -> git_credential_pb2.GitCredential:
        return await self._creds.get_git_credential(req)

    def list_git_credentials(
        self, req: git_credential_pb2.ListGitCredentialsRequest
    ) -> AsyncGenerator[git_credential_pb2.GitCredential, None]:
        return list_all(
            req,
            self._creds.list_git_credentials,
            lambda res: res.git_credentials,
            lambda res: res.next_page_token,
        )

    async def delete_git_credential(self, req: git_credential_pb2.DeleteGitCredentialRequest) -> None:
        await self._creds.delete_git_credential(req)

    async def get_git_hub_install_url(self, req: github_app_pb2.GetGitHubInstallUrlRequest) -> str:
        res = await self._github.get_git_hub_install_url(req)
        return res.install_url

    async def complete_git_hub_installation(
        self, req: github_app_pb2.CompleteGitHubInstallationRequest
    ) -> github_app_pb2.GitHubInstallation:
        return await self._github.complete_git_hub_installation(req)

    async def list_git_hub_installations(
        self, req: github_app_pb2.ListGitHubInstallationsRequest
    ) -> list[github_app_pb2.GitHubInstallation]:
        res = await self._github.list_git_hub_installations(req)
        return list(res.installations)

    async def delete_git_hub_installation(self, req: github_app_pb2.DeleteGitHubInstallationRequest) -> None:
        await self._github.delete_git_hub_installation(req)

    async def list_git_hub_repositories(
        self, req: github_app_pb2.ListGitHubRepositoriesRequest
    ) -> list[github_app_pb2.GitHubRepository]:
        res = await self._github.list_git_hub_repositories(req)
        return list(res.repositories)
