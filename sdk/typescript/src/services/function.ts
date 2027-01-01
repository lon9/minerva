import { Code, ConnectError } from "@connectrpc/connect";
import type { Client } from "../client.js";
import { FunctionService } from "../gen/paas/function/v1/function_pb.js";
import { type PollOptions, pollUntil } from "../poll.js";
import { isSettled } from "../status.js";
import { DEFAULT_CREATE_RETRY } from "./application.js";
import { type In, listAll, type RetryOptions, retryUnavailable } from "./util.js";

export interface FunctionClientOptions {
  createRetry?: RetryOptions;
}

/** 1:1 wrapper over FunctionService (versions, deploy and invoke included). */
export function functionClient(client: Client, options: FunctionClientOptions = {}) {
  const svc = client.service(FunctionService);
  const retry = options.createRetry ?? DEFAULT_CREATE_RETRY;

  const listFunctionVersions = (req: Omit<In<typeof svc.listFunctionVersions>, "pageToken">) =>
    listAll(req, async (r) => {
      const res = await svc.listFunctionVersions(r);
      return { items: res.versions, nextPageToken: res.nextPageToken };
    });

  return {
    createFunction: (req: In<typeof svc.createFunction>) => retryUnavailable(() => svc.createFunction(req), retry),
    getFunction: (req: In<typeof svc.getFunction>) => svc.getFunction(req),
    listFunctions: (req: Omit<In<typeof svc.listFunctions>, "pageToken">) =>
      listAll(req, async (r) => {
        const res = await svc.listFunctions(r);
        return { items: res.functions, nextPageToken: res.nextPageToken };
      }),
    updateFunction: (req: In<typeof svc.updateFunction>) => svc.updateFunction(req),
    deleteFunction: async (req: In<typeof svc.deleteFunction>): Promise<void> => {
      await svc.deleteFunction(req);
    },
    createFunctionVersion: (req: In<typeof svc.createFunctionVersion>) => svc.createFunctionVersion(req),
    getFunctionVersion: (req: In<typeof svc.getFunctionVersion>) => svc.getFunctionVersion(req),
    listFunctionVersions,
    activateFunctionVersion: (req: In<typeof svc.activateFunctionVersion>) => svc.activateFunctionVersion(req),
    deployFunction: (req: In<typeof svc.deployFunction>) => svc.deployFunction(req),
    getFunctionSource: (req: In<typeof svc.getFunctionSource>) => svc.getFunctionSource(req),
    invokeFunction: (req: In<typeof svc.invokeFunction>) => svc.invokeFunction(req),

    /**
     * Waits until the version built by `buildId` settles (Available/Failed/Stopped/Deleted) and
     * returns it. The version does not exist until the build creates it, so "not listed yet" keeps waiting.
     */
    waitFunctionVersion: (
      req: Omit<In<typeof svc.listFunctionVersions>, "pageToken">,
      buildId: string,
      poll: PollOptions = {},
    ) =>
      pollUntil(
        async (signal) => {
          try {
            for await (const v of listFunctionVersions({ ...req })) {
              if (v.buildId === buildId) return v;
            }
            return undefined;
          } catch (e) {
            if (signal?.aborted) throw signal.reason;
            throw ConnectError.from(e, Code.Unknown);
          }
        },
        (v) => v !== undefined && isSettled(v.status),
        poll,
      ),
  };
}

export type FunctionClient = ReturnType<typeof functionClient>;
