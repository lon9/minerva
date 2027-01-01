import { Code, ConnectError } from "@connectrpc/connect";
import type { Client } from "../client.js";
import { DatabaseService } from "../gen/paas/database/v1/database_pb.js";
import { type PollOptions, pollUntil, pollUntilGone } from "../poll.js";
import { isSettled } from "../status.js";
import { DEFAULT_CREATE_RETRY } from "./application.js";
import { type In, listAll, type RetryOptions, retryUnavailable } from "./util.js";

export interface DatabaseClientOptions {
  createRetry?: RetryOptions;
}

type ListOf<F extends (...args: never[]) => unknown> = Omit<In<F>, "pageToken">;

/** 1:1 wrapper over DatabaseService. */
export function databaseClient(client: Client, options: DatabaseClientOptions = {}) {
  const svc = client.service(DatabaseService);
  const retry = options.createRetry ?? DEFAULT_CREATE_RETRY;
  const getDatabase = (req: In<typeof svc.getDatabase>, signal?: AbortSignal) => svc.getDatabase(req, { signal });

  return {
    createDatabase: (req: In<typeof svc.createDatabase>) => retryUnavailable(() => svc.createDatabase(req), retry),
    getDatabase: (req: In<typeof svc.getDatabase>) => svc.getDatabase(req),
    listDatabases: (req: ListOf<typeof svc.listDatabases>) =>
      listAll(req, async (r) => {
        const res = await svc.listDatabases(r);
        return { items: res.databases, nextPageToken: res.nextPageToken };
      }),
    updateDatabase: (req: In<typeof svc.updateDatabase>) => svc.updateDatabase(req),
    deleteDatabase: (req: In<typeof svc.deleteDatabase>) => svc.deleteDatabase(req),
    stopDatabase: (req: In<typeof svc.stopDatabase>) => svc.stopDatabase(req),
    startDatabase: (req: In<typeof svc.startDatabase>) => svc.startDatabase(req),
    getConnectionInfo: (req: In<typeof svc.getConnectionInfo>) => svc.getConnectionInfo(req),
    readDatabaseCredentials: (req: In<typeof svc.readDatabaseCredentials>) => svc.readDatabaseCredentials(req),
    rotateDatabaseCredentials: (req: In<typeof svc.rotateDatabaseCredentials>) => svc.rotateDatabaseCredentials(req),
    listBackups: (req: ListOf<typeof svc.listBackups>) =>
      listAll(req, async (r) => {
        const res = await svc.listBackups(r);
        return { items: res.backups, nextPageToken: res.nextPageToken };
      }),
    /** Waits until the Backup settles. There is no GetBackup, so one missing from the list is NotFound. */
    waitBackup: (req: ListOf<typeof svc.listBackups>, backupId: string, poll: PollOptions = {}) =>
      pollUntil(
        async (signal) => {
          const backups = listAll(req, async (r) => {
            const res = await svc.listBackups(r, { signal });
            return { items: res.backups, nextPageToken: res.nextPageToken };
          });
          for await (const backup of backups) {
            if (backup.backupId === backupId) return backup;
          }
          throw new ConnectError(`backup ${backupId} is not listed`, Code.NotFound);
        },
        (b) => isSettled(b.status),
        poll,
      ),
    /** Waits until it is gone; rejects when the deletion is blocked. */
    waitDatabaseDeleted: (req: In<typeof svc.getDatabase>, poll: PollOptions = {}) =>
      pollUntilGone((signal) => getDatabase(req, signal), poll),
    triggerBackup: (req: In<typeof svc.triggerBackup>) => svc.triggerBackup(req),
    getUsage: (req: In<typeof svc.getUsage>) => svc.getUsage(req),
    getLimits: async (req: In<typeof svc.getLimits>) => (await svc.getLimits(req)).limits,
    listRestorePoints: (req: In<typeof svc.listRestorePoints>) => svc.listRestorePoints(req),

    /** Waits until the database settles (Available/Failed/Stopped/Deleted) and returns it. */
    waitDatabase: (req: In<typeof svc.getDatabase>, poll: PollOptions = {}) =>
      pollUntil(
        (signal) => getDatabase(req, signal),
        (d) => isSettled(d.status),
        poll,
      ),
  };
}

export type DatabaseClient = ReturnType<typeof databaseClient>;
