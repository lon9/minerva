import type { Client } from "../client.js";
import { followAgain } from "../follow.js";
import { BuildService } from "../gen/paas/build/v1/build_pb.js";
import { type PollOptions, pollUntil } from "../poll.js";
import { isSettled } from "../status.js";
import { type In, listAll } from "./util.js";

/** 1:1 wrapper over BuildService. */
export function buildClient(client: Client) {
  const svc = client.service(BuildService);
  const getBuild = (req: In<typeof svc.getBuild>, signal?: AbortSignal) => svc.getBuild(req, { signal });
  return {
    createSourceUpload: (req: In<typeof svc.createSourceUpload>) => svc.createSourceUpload(req),
    triggerBuild: (req: In<typeof svc.triggerBuild>) => svc.triggerBuild(req),
    getBuild: (req: In<typeof svc.getBuild>) => getBuild(req),
    cancelBuild: (req: In<typeof svc.cancelBuild>) => svc.cancelBuild(req),
    listBuilds: (req: Omit<In<typeof svc.listBuilds>, "pageToken">) =>
      listAll(req, async (r) => {
        const res = await svc.listBuilds(r);
        return { items: res.builds, nextPageToken: res.nextPageToken };
      }),
    /** The build log so far. */
    getBuildLogs: async (req: In<typeof svc.getBuildLogs>): Promise<string> => (await svc.getBuildLogs(req)).content,
    /**
     * Streams log chunks until the build ends; aborting `signal` or leaving the loop closes the
     * stream. A stream the server ends before the build does is followed again, yielding only new text.
     */
    followBuildLogs: (
      req: In<typeof svc.followBuildLogs>,
      signal?: AbortSignal,
    ): AsyncGenerator<string, void, undefined> => {
      let received = 0;
      return followAgain(async function* () {
        // Every stream starts at the beginning of the log.
        let skip = received;
        for await (const { content } of svc.followBuildLogs(req, { signal })) {
          const seen = Math.min(skip, content.length);
          skip -= seen;
          if (seen > 0 && seen === content.length) continue;
          received += content.length - seen;
          yield content.slice(seen);
        }
      }, signal);
    },
    /** Waits until the build settles (Available/Failed/Stopped) and returns it, also when it Failed. */
    waitBuild: (req: In<typeof svc.getBuild>, poll: PollOptions = {}) =>
      pollUntil(
        (signal) => getBuild(req, signal),
        (b) => isSettled(b.status),
        poll,
      ),
  };
}

export type BuildClient = ReturnType<typeof buildClient>;
