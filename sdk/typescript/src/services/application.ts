import type { MessageInitShape } from "@bufbuild/protobuf";
import type { Client } from "../client.js";
import {
  ApplicationService,
  type CreateApplicationRequestSchema,
  type DeleteApplicationRequestSchema,
  type GetApplicationRequestSchema,
  type GetAutoActivateRequestSchema,
  type ListApplicationsRequestSchema,
  type ResumeApplicationRequestSchema,
  type RotateWebhookSecretRequestSchema,
  type SetAutoActivateRequestSchema,
  type SuspendApplicationRequestSchema,
  type UpdateApplicationRequestSchema,
} from "../gen/paas/application/v1/application_pb.js";
import {
  type CreateGitCredentialRequestSchema,
  type DeleteGitCredentialRequestSchema,
  type GetGitCredentialRequestSchema,
  GitCredentialService,
  type ListGitCredentialsRequestSchema,
} from "../gen/paas/application/v1/git_credential_pb.js";
import {
  type CompleteGitHubInstallationRequestSchema,
  type DeleteGitHubInstallationRequestSchema,
  type GetGitHubInstallUrlRequestSchema,
  GitHubAppService,
  type ListGitHubInstallationsRequestSchema,
  type ListGitHubRepositoriesRequestSchema,
} from "../gen/paas/application/v1/github_app_pb.js";
import {
  type CreateJobRequestSchema,
  type DeleteJobRequestSchema,
  type GetJobRequestSchema,
  JobService,
  type ListJobRunsRequestSchema,
  type ListJobsRequestSchema,
  type RunJobRequestSchema,
  type UpdateJobRequestSchema,
} from "../gen/paas/application/v1/job_pb.js";
import {
  type CreateVolumeRequestSchema,
  type DeleteVolumeRequestSchema,
  type GetVolumeRequestSchema,
  type ListVolumesRequestSchema,
  type UpdateVolumeRequestSchema,
  VolumeService,
} from "../gen/paas/application/v1/volume_pb.js";
import { type PollOptions, pollUntil, pollUntilGone } from "../poll.js";
import { isBlocked, isSettled } from "../status.js";
import { type ListInit, listAll, type RetryOptions, retryUnavailable } from "./util.js";

/** Reasons that leave a Job in progress until the user changes something. */
const JOB_STUCK_REASONS = new Set(["ConfigNotFound", "ImageUnavailable"]);

/**
 * The first Create in an Environment answers UNAVAILABLE until the Orchestrator has made the
 * Namespace (a few seconds), so Create calls retry (same defaults as sdk/go).
 */
export const DEFAULT_CREATE_RETRY: RetryOptions = { attempts: 5, backoffMs: 1000 };

export interface ApplicationClientOptions {
  createRetry?: RetryOptions;
}

/** 1:1 wrapper over ApplicationService, JobService, VolumeService, GitCredentialService and GitHubAppService. */
export function applicationClient(client: Client, options: ApplicationClientOptions = {}) {
  const retry = options.createRetry ?? DEFAULT_CREATE_RETRY;
  const apps = client.service(ApplicationService);
  const jobs = client.service(JobService);
  const volumes = client.service(VolumeService);
  const creds = client.service(GitCredentialService);
  const github = client.service(GitHubAppService);

  return {
    createApplication: (req: MessageInitShape<typeof CreateApplicationRequestSchema>) =>
      retryUnavailable(() => apps.createApplication(req), retry),
    getApplication: (req: MessageInitShape<typeof GetApplicationRequestSchema>) => apps.getApplication(req),
    /** Waits until the Application settles (Stopped without an active Release) or is blocked on the user. */
    waitApplication: (req: MessageInitShape<typeof GetApplicationRequestSchema>, poll: PollOptions = {}) =>
      pollUntil(
        (signal) => apps.getApplication(req, { signal }),
        (a) => isSettled(a.status) || isBlocked(a.status),
        poll,
      ),
    listApplications: (req: ListInit<typeof ListApplicationsRequestSchema>) =>
      listAll(req, async (r) => {
        const res = await apps.listApplications(r);
        return { items: res.applications, nextPageToken: res.nextPageToken };
      }),
    updateApplication: (req: MessageInitShape<typeof UpdateApplicationRequestSchema>) => apps.updateApplication(req),
    suspendApplication: (req: MessageInitShape<typeof SuspendApplicationRequestSchema>) => apps.suspendApplication(req),
    resumeApplication: (req: MessageInitShape<typeof ResumeApplicationRequestSchema>) => apps.resumeApplication(req),
    deleteApplication: async (req: MessageInitShape<typeof DeleteApplicationRequestSchema>): Promise<void> => {
      await apps.deleteApplication(req);
    },
    rotateWebhookSecret: (req: MessageInitShape<typeof RotateWebhookSecretRequestSchema>) =>
      apps.rotateWebhookSecret(req),
    setAutoActivate: async (req: MessageInitShape<typeof SetAutoActivateRequestSchema>): Promise<boolean> =>
      (await apps.setAutoActivate(req)).autoActivate,
    getAutoActivate: async (req: MessageInitShape<typeof GetAutoActivateRequestSchema>): Promise<boolean> =>
      (await apps.getAutoActivate(req)).autoActivate,

    createJob: (req: MessageInitShape<typeof CreateJobRequestSchema>) =>
      retryUnavailable(() => jobs.createJob(req), retry),
    getJob: (req: MessageInitShape<typeof GetJobRequestSchema>) => jobs.getJob(req),
    /** Waits until the Job settles or is blocked on the user. */
    waitJob: (req: MessageInitShape<typeof GetJobRequestSchema>, poll: PollOptions = {}) =>
      pollUntil(
        (signal) => jobs.getJob(req, { signal }),
        (j) => isSettled(j.status) || isBlocked(j.status) || JOB_STUCK_REASONS.has(j.status?.reason ?? ""),
        poll,
      ),
    listJobs: (req: ListInit<typeof ListJobsRequestSchema>) =>
      listAll(req, async (r) => {
        const res = await jobs.listJobs(r);
        return { items: res.jobs, nextPageToken: res.nextPageToken };
      }),
    updateJob: (req: MessageInitShape<typeof UpdateJobRequestSchema>) => jobs.updateJob(req),
    deleteJob: async (req: MessageInitShape<typeof DeleteJobRequestSchema>): Promise<void> => {
      await jobs.deleteJob(req);
    },
    /** Starts a run and returns its name. */
    runJob: async (req: MessageInitShape<typeof RunJobRequestSchema>): Promise<string> =>
      (await jobs.runJob(req)).runName,
    listJobRuns: async (req: MessageInitShape<typeof ListJobRunsRequestSchema>) => (await jobs.listJobRuns(req)).runs,

    createVolume: (req: MessageInitShape<typeof CreateVolumeRequestSchema>) =>
      retryUnavailable(() => volumes.createVolume(req), retry),
    /** Waits until the Volume settles, is blocked, or waits for its first mount (WaitingForFirstConsumer). */
    waitVolume: (req: MessageInitShape<typeof GetVolumeRequestSchema>, poll: PollOptions = {}) =>
      pollUntil(
        (signal) => volumes.getVolume(req, { signal }),
        (v) => isSettled(v.status) || isBlocked(v.status) || v.status?.reason === "WaitingForFirstConsumer",
        poll,
      ),
    /** Waits until it is gone; rejects when the deletion is blocked. */
    waitVolumeDeleted: (req: MessageInitShape<typeof GetVolumeRequestSchema>, poll: PollOptions = {}) =>
      pollUntilGone((signal) => volumes.getVolume(req, { signal }), poll),
    getVolume: (req: MessageInitShape<typeof GetVolumeRequestSchema>) => volumes.getVolume(req),
    listVolumes: (req: ListInit<typeof ListVolumesRequestSchema>) =>
      listAll(req, async (r) => {
        const res = await volumes.listVolumes(r);
        return { items: res.volumes, nextPageToken: res.nextPageToken };
      }),
    updateVolume: (req: MessageInitShape<typeof UpdateVolumeRequestSchema>) => volumes.updateVolume(req),
    deleteVolume: async (req: MessageInitShape<typeof DeleteVolumeRequestSchema>): Promise<void> => {
      await volumes.deleteVolume(req);
    },

    createGitCredential: (req: MessageInitShape<typeof CreateGitCredentialRequestSchema>) =>
      retryUnavailable(() => creds.createGitCredential(req), retry),
    getGitCredential: (req: MessageInitShape<typeof GetGitCredentialRequestSchema>) => creds.getGitCredential(req),
    listGitCredentials: (req: ListInit<typeof ListGitCredentialsRequestSchema>) =>
      listAll(req, async (r) => {
        const res = await creds.listGitCredentials(r);
        return { items: res.gitCredentials, nextPageToken: res.nextPageToken };
      }),
    deleteGitCredential: async (req: MessageInitShape<typeof DeleteGitCredentialRequestSchema>): Promise<void> => {
      await creds.deleteGitCredential(req);
    },

    getGitHubInstallUrl: async (req: MessageInitShape<typeof GetGitHubInstallUrlRequestSchema>): Promise<string> =>
      (await github.getGitHubInstallUrl(req)).installUrl,
    completeGitHubInstallation: (req: MessageInitShape<typeof CompleteGitHubInstallationRequestSchema>) =>
      github.completeGitHubInstallation(req),
    listGitHubInstallations: async (req: MessageInitShape<typeof ListGitHubInstallationsRequestSchema>) =>
      (await github.listGitHubInstallations(req)).installations,
    deleteGitHubInstallation: async (
      req: MessageInitShape<typeof DeleteGitHubInstallationRequestSchema>,
    ): Promise<void> => {
      await github.deleteGitHubInstallation(req);
    },
    listGitHubRepositories: async (req: MessageInitShape<typeof ListGitHubRepositoriesRequestSchema>) =>
      (await github.listGitHubRepositories(req)).repositories,
  };
}

export type ApplicationClient = ReturnType<typeof applicationClient>;
