import { randomUUID } from "node:crypto";
import { link, open, readFile, rename, rm, stat, utimes } from "node:fs/promises";
import { setTimeout as sleep } from "node:timers/promises";
import { Code, ConnectError } from "@connectrpc/connect";

// The lock on credentials.json (docs/design/sdk-common-behavior.md section 4). Every SDK takes it the
// same way, so the protocol is the exclusive creation of a file: Node.js has no flock.
export const LOCK_SUFFIX = ".lock";
/** A lock left untouched for this long is taken over. Its owner touches it five times as often. */
export const LOCK_STALE_MS = 10_000;
/** Longer than one token request of any SDK. */
export const LOCK_WAIT_TIMEOUT_MS = 45_000;
const POLL_MS = 50;

export interface FileLockOptions {
  staleMs?: number;
  waitTimeoutMs?: number;
}

const WINDOWS_PATIENCE_MS = 2_000;

/**
 * Runs fn again for a moment when it fails on Windows, which refuses to replace or remove a file while
 * another process has it open, if only to read it. Elsewhere fn runs once.
 */
export async function retryWhileOpen<T>(fn: () => Promise<T>, platform: string = process.platform): Promise<T> {
  for (const start = performance.now(); ; await sleep(5)) {
    try {
      return await fn();
    } catch (e) {
      const gone = (e as NodeJS.ErrnoException).code === "ENOENT";
      if (platform !== "win32" || gone || performance.now() - start > WINDOWS_PATIENCE_MS) throw e;
    }
  }
}

/** Runs fn while this caller, of all processes and SDKs, holds the lock file at path. */
export async function withFileLock<T>(path: string, fn: () => Promise<T>, o: FileLockOptions = {}): Promise<T> {
  const release = await acquire(path, o.staleMs ?? LOCK_STALE_MS, o.waitTimeoutMs ?? LOCK_WAIT_TIMEOUT_MS);
  try {
    return await fn();
  } finally {
    await release();
  }
}

async function acquire(path: string, staleMs: number, waitTimeoutMs: number): Promise<() => Promise<void>> {
  const owner = randomUUID();
  // performance.now() is this process's own monotonic clock: the file's mtime may come from another
  // machine, or predate a suspend that also stopped the owner.
  const deadline = performance.now() + waitTimeoutMs;
  let seen: LockState | undefined;
  let seenAt = 0;
  while (!(await create(path, owner))) {
    const now = await read(path);
    if (now) {
      if (!seen || now.owner !== seen.owner || now.touchedMs !== seen.touchedMs) {
        seen = now;
        seenAt = performance.now();
      } else if (performance.now() - seenAt >= staleMs) {
        await breakStale(path, seen.owner, owner);
        seen = undefined;
        continue;
      }
    }
    if (performance.now() >= deadline)
      throw new ConnectError(`timed out waiting for the lock ${path} held by another process`, Code.Unavailable);
    await sleep(POLL_MS);
  }
  return hold(path, owner, staleMs);
}

async function create(path: string, owner: string): Promise<boolean> {
  try {
    const f = await open(path, "wx", 0o600);
    try {
      await f.writeFile(owner);
    } finally {
      await f.close();
    }
    return true;
  } catch (e) {
    const code = (e as NodeJS.ErrnoException).code;
    if (code === "EEXIST") return false;
    // Windows denies access to the name of a file that is being removed.
    if (process.platform === "win32" && (code === "EPERM" || code === "EACCES")) return false;
    throw new ConnectError(
      `lock credentials file: ${(e as Error).message}`,
      Code.Unauthenticated,
      undefined,
      undefined,
      e,
    );
  }
}

/** What a waiter compares: a lock that a live owner holds changes its mtime. */
interface LockState {
  owner: string;
  touchedMs: number;
}

async function read(path: string): Promise<LockState | undefined> {
  try {
    const { mtimeMs } = await stat(path);
    return { owner: await readFile(path, "utf8"), touchedMs: mtimeMs };
  } catch {
    return undefined;
  }
}

/** Touches the lock until the returned function removes it. */
function hold(path: string, owner: string, staleMs: number): () => Promise<void> {
  const heartbeat = setInterval(() => {
    const now = new Date();
    utimes(path, now, now).catch(() => {});
  }, staleMs / 5);
  heartbeat.unref();
  return async () => {
    clearInterval(heartbeat);
    // Not ours any more if this process was suspended for so long that a waiter took it over.
    if ((await read(path))?.owner === owner) await retryWhileOpen(() => rm(path, { force: true })).catch(() => {});
  };
}

/**
 * Removes the lock of staleOwner. Another waiter may have done so already and hold a new lock at the
 * same path, so the file is moved aside, looked at, and put back if it is not the stale one.
 */
async function breakStale(path: string, staleOwner: string, self: string): Promise<void> {
  const aside = `${path}.${self}`;
  try {
    await retryWhileOpen(() => rename(path, aside));
  } catch {
    return;
  }
  const moved = await read(aside);
  // link fails, rightly, if someone holds the lock by now.
  if (moved && moved.owner !== staleOwner) await link(aside, path).catch(() => {});
  await retryWhileOpen(() => rm(aside, { force: true })).catch(() => {});
}
