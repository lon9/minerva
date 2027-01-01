import { chmod, mkdir, readFile, rename, stat, writeFile } from "node:fs/promises";
import { homedir } from "node:os";
import { dirname, join } from "node:path";
import { Code, ConnectError } from "@connectrpc/connect";
import { LOCK_SUFFIX, retryWhileOpen, withFileLock } from "./filelock.js";

/** One profile's saved credentials (sdk-common-behavior.md section 4); User and ServiceAccount are exclusive. */
export interface Credentials {
  refreshToken?: string;
  accessToken?: string;
  /** ISO 8601; empty/absent means unknown (treated as expired). */
  expiry?: string;
  serviceAccountClientId?: string;
  serviceAccountClientSecret?: string;
}

interface WireCredentials {
  refresh_token?: string;
  access_token?: string;
  expiry?: string;
  service_account_client_id?: string;
  service_account_client_secret?: string;
}

const ZERO_EXPIRY = "0001-01-01T00:00:00Z";

/** `$XDG_CONFIG_HOME/minerva/credentials.json`, else `~/.config/minerva/credentials.json`. */
export function defaultCredentialsPath(env: NodeJS.ProcessEnv = process.env): string {
  const base = env.XDG_CONFIG_HOME || join(homedir(), ".config");
  return join(base, "minerva", "credentials.json");
}

/** credentials.json shared with the Go SDK and CLI. Reads reject files readable by group/other. */
export class Store {
  constructor(readonly path: string = defaultCredentialsPath()) {}

  async load(profile: string): Promise<Credentials> {
    const all = await this.readAll();
    const c = Object.hasOwn(all, profile) ? all[profile] : undefined;
    if (!c) throw new ConnectError(`no saved credentials for profile "${profile}"`, Code.Unauthenticated);
    return fromWire(c);
  }

  async save(profile: string, creds: Credentials): Promise<void> {
    await this.locked((save) => save(profile, creds));
  }

  /** Runs fn while no other process, of any minerva SDK or CLI, changes the file; fn saves with its argument. */
  async locked<T>(fn: (save: (profile: string, creds: Credentials) => Promise<void>) => Promise<T>): Promise<T> {
    await mkdir(dirname(this.path), { recursive: true, mode: 0o700 });
    return withFileLock(this.path + LOCK_SUFFIX, () => fn((profile, creds) => this.saveLocked(profile, creds)));
  }

  private async saveLocked(profile: string, creds: Credentials): Promise<void> {
    let all: Record<string, WireCredentials> = {};
    try {
      all = await this.readAll();
    } catch (e) {
      if (!isNotFound(e)) throw e;
    }
    await this.writeAll({ ...all, [profile]: toWire(creds) });
  }

  async delete(profile: string): Promise<void> {
    await this.locked(async () => {
      const { [profile]: _removed, ...rest } = await this.readAll();
      await this.writeAll(rest);
    });
  }

  private async readAll(): Promise<Record<string, WireCredentials>> {
    const st = await stat(this.path);
    if (process.platform !== "win32" && (st.mode & 0o077) !== 0)
      throw new ConnectError(
        `credentials file ${this.path} has mode ${(st.mode & 0o777).toString(8)}; it must not be accessible by group or others (chmod 600)`,
        Code.Unauthenticated,
      );
    const data = await retryWhileOpen(() => readFile(this.path, "utf8"));
    let parsed: unknown;
    try {
      parsed = JSON.parse(data);
    } catch (e) {
      throw new ConnectError(`parse credentials file ${this.path}: ${(e as Error).message}`, Code.Unauthenticated);
    }
    if (typeof parsed !== "object" || parsed === null || Array.isArray(parsed))
      throw new ConnectError(`parse credentials file ${this.path}: not an object`, Code.Unauthenticated);
    return parsed as Record<string, WireCredentials>;
  }

  private async writeAll(all: Record<string, WireCredentials>): Promise<void> {
    const tmp = `${this.path}.${process.pid}.tmp`;
    await writeFile(tmp, `${JSON.stringify(all, null, 2)}\n`, { mode: 0o600 });
    await chmod(tmp, 0o600);
    await retryWhileOpen(() => rename(tmp, this.path));
  }
}

export function isNotFound(e: unknown): boolean {
  return (e as NodeJS.ErrnoException)?.code === "ENOENT";
}

function fromWire(w: WireCredentials): Credentials {
  return {
    refreshToken: w.refresh_token || undefined,
    accessToken: w.access_token || undefined,
    expiry: w.expiry && w.expiry !== ZERO_EXPIRY ? w.expiry : undefined,
    serviceAccountClientId: w.service_account_client_id || undefined,
    serviceAccountClientSecret: w.service_account_client_secret || undefined,
  };
}

function toWire(c: Credentials): WireCredentials {
  const w: WireCredentials = {};
  if (c.refreshToken) w.refresh_token = c.refreshToken;
  if (c.accessToken) w.access_token = c.accessToken;
  w.expiry = c.expiry ?? ZERO_EXPIRY;
  if (c.serviceAccountClientId) w.service_account_client_id = c.serviceAccountClientId;
  if (c.serviceAccountClientSecret) w.service_account_client_secret = c.serviceAccountClientSecret;
  return w;
}
