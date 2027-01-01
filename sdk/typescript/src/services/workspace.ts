import type { Client } from "../client.js";
import { WorkspaceService } from "../gen/paas/workspace/v1/workspace_pb.js";
import { type PollOptions, pollUntil } from "../poll.js";
import { isSettled } from "../status.js";
import { DEFAULT_CREATE_RETRY } from "./application.js";
import { type In, listAll, type RetryOptions, retryUnavailable } from "./util.js";

// A call that runs in the Pod may take longer than the 30 s a call gets by default: the server
// allows a command 30 s unless asked otherwise, and at most 45 s. Its deadline is that limit plus a
// margin for the answer to come back.
const DEFAULT_COMMAND_SECONDS = 30;
const MAX_COMMAND_SECONDS = 45;
const ANSWER_MARGIN_SECONDS = 15;
const commandDeadline = (seconds: number) => ({ timeoutMs: (seconds + ANSWER_MARGIN_SECONDS) * 1000 });

export interface WorkspaceClientOptions {
  createRetry?: RetryOptions;
}

type ListOf<F extends (...args: never[]) => unknown> = Omit<In<F>, "pageToken">;

/** 1:1 wrapper over WorkspaceService. */
export function workspaceClient(client: Client, options: WorkspaceClientOptions = {}) {
  const svc = client.service(WorkspaceService);
  const retry = options.createRetry ?? DEFAULT_CREATE_RETRY;
  const getWorkspace = (req: In<typeof svc.getWorkspace>, signal?: AbortSignal) => svc.getWorkspace(req, { signal });

  return {
    createWorkspace: (req: In<typeof svc.createWorkspace>) => retryUnavailable(() => svc.createWorkspace(req), retry),
    getWorkspace: (req: In<typeof svc.getWorkspace>) => svc.getWorkspace(req),
    listWorkspaces: (req: ListOf<typeof svc.listWorkspaces>) =>
      listAll(req, async (r) => {
        const res = await svc.listWorkspaces(r);
        return { items: res.workspaces, nextPageToken: res.nextPageToken };
      }),
    listWorkspaceImages: (req: In<typeof svc.listWorkspaceImages>) => svc.listWorkspaceImages(req),
    deleteWorkspace: (req: In<typeof svc.deleteWorkspace>) => svc.deleteWorkspace(req),
    /** Runs one command. It is never retried: sending it again runs it again. */
    execCommand: (req: In<typeof svc.execCommand>) =>
      svc.execCommand(req, commandDeadline(req.timeoutSeconds || DEFAULT_COMMAND_SECONDS)),
    /** Starts a command that may outlive the call and returns its execId. Never retried. */
    startExec: (req: In<typeof svc.startExec>) => svc.startExec(req),
    /** Reads the state and output of a started command; waitSeconds waits for it to end first. */
    getExec: (req: In<typeof svc.getExec>) => svc.getExec(req, commandDeadline(req.waitSeconds ?? 0)),
    writeFile: (req: In<typeof svc.writeFile>) => svc.writeFile(req, commandDeadline(MAX_COMMAND_SECONDS)),
    readFile: (req: In<typeof svc.readFile>) => svc.readFile(req, commandDeadline(MAX_COMMAND_SECONDS)),

    /** Waits until the workspace settles (Available/Failed) and returns it. */
    waitWorkspace: (req: In<typeof svc.getWorkspace>, poll: PollOptions = {}) =>
      pollUntil(
        (signal) => getWorkspace(req, signal),
        (w) => isSettled(w.status),
        poll,
      ),
  };
}

export type WorkspaceClient = ReturnType<typeof workspaceClient>;
