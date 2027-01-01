import type { Client } from "../client.js";
import { ResourcePhase } from "../gen/paas/common/v1/status_pb.js";
import { ProjectService } from "../gen/paas/project/v1/project_pb.js";
import { type PollOptions, pollUntil } from "../poll.js";
import { isBlocked, isSettled } from "../status.js";
import { type In, listAll } from "./util.js";

type ListOf<F extends (...args: never[]) => unknown> = Omit<In<F>, "pageToken">;

/** 1:1 wrapper over ProjectService. */
/** Reasons that leave an Environment in progress until the user takes the next step. */
const ENVIRONMENT_PARKED_REASONS = new Set(["AwaitingProvisioning", "NoWorkloadServiceEnabled"]);

export function projectClient(client: Client) {
  const svc = client.service(ProjectService);
  return {
    createProject: (req: In<typeof svc.createProject>) => svc.createProject(req),
    getProject: (req: In<typeof svc.getProject>) => svc.getProject(req),
    listProjects: (req: ListOf<typeof svc.listProjects> = {}) =>
      listAll(req, async (r) => {
        const res = await svc.listProjects(r);
        return { items: res.projects, nextPageToken: res.nextPageToken };
      }),
    updateProject: (req: In<typeof svc.updateProject>) => svc.updateProject(req),
    deleteProject: async (req: In<typeof svc.deleteProject>): Promise<void> => {
      await svc.deleteProject(req);
    },
    undeleteProject: (req: In<typeof svc.undeleteProject>) => svc.undeleteProject(req),

    createEnvironment: (req: In<typeof svc.createEnvironment>) => svc.createEnvironment(req),
    getEnvironment: (req: In<typeof svc.getEnvironment>) => svc.getEnvironment(req),
    /** Waits until the Environment settles, is blocked, or waits for its first workload. */
    waitEnvironment: (req: In<typeof svc.getEnvironment>, poll: PollOptions = {}) =>
      pollUntil(
        (signal) => svc.getEnvironment(req, { signal }),
        (r) => isSettled(r.status) || isBlocked(r.status) || ENVIRONMENT_PARKED_REASONS.has(r.status?.reason ?? ""),
        poll,
      ),
    listEnvironments: (req: ListOf<typeof svc.listEnvironments>) =>
      listAll(req, async (r) => {
        const res = await svc.listEnvironments(r);
        return { items: res.environments, nextPageToken: res.nextPageToken };
      }),
    updateEnvironment: (req: In<typeof svc.updateEnvironment>) => svc.updateEnvironment(req),
    deleteEnvironment: async (req: In<typeof svc.deleteEnvironment>): Promise<void> => {
      await svc.deleteEnvironment(req);
    },

    createTask: (req: In<typeof svc.createTask>) => svc.createTask(req),
    getTask: (req: In<typeof svc.getTask>) => svc.getTask(req),
    listTasks: (req: ListOf<typeof svc.listTasks>) =>
      listAll(req, async (r) => {
        const res = await svc.listTasks(r);
        return { items: res.tasks, nextPageToken: res.nextPageToken };
      }),
    extendTask: (req: In<typeof svc.extendTask>) => svc.extendTask(req),
    closeTask: (req: In<typeof svc.closeTask>) => svc.closeTask(req),

    enableService: async (req: In<typeof svc.enableService>) => (await svc.enableService(req)).enabledService,
    disableService: async (req: In<typeof svc.disableService>): Promise<void> => {
      await svc.disableService(req);
    },
    listEnabledServices: async (req: In<typeof svc.listEnabledServices>) =>
      (await svc.listEnabledServices(req)).enabledServices,
    /**
     * Waits until authorization has applied the enablement. Calls to the service may be refused before
     * that, and calling it to find out keeps the refusal cached for a few seconds.
     */
    waitServiceActive: (req: { projectId: string; serviceName: string }, poll: PollOptions = {}) =>
      pollUntil(
        async (signal) => {
          const res = await svc.listEnabledServices({ projectId: req.projectId }, { signal });
          const found = res.enabledServices.find((s) => s.serviceName === req.serviceName);
          if (!found) throw new Error(`service "${req.serviceName}" is not enabled on project ${req.projectId}`);
          return found;
        },
        (s) => s.status?.phase === ResourcePhase.AVAILABLE,
        poll,
      ),
    listAvailableServices: async (req: In<typeof svc.listAvailableServices>) =>
      (await svc.listAvailableServices(req)).services,
  };
}

export type ProjectClient = ReturnType<typeof projectClient>;
