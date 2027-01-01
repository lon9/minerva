import { mkdtemp, readFile, writeFile } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { Code, ConnectError } from "@connectrpc/connect";
import { describe, expect, test } from "vitest";
import { Store } from "./auth/credentials.js";
import type { FetchFn } from "./auth/oauth.js";
import { Resolver } from "./auth/resolver.js";
import { paginate } from "./paging.js";
import { pollUntil } from "./poll.js";

// Golden fixtures shared with the other SDK languages (sdk/testdata, docs/design/sdk-common-behavior.md).
const load = async <T>(name: string): Promise<T> =>
  JSON.parse(await readFile(new URL(`../../testdata/${name}.json`, import.meta.url), "utf8")) as T;

interface PagingCase {
  name: string;
  pages: Record<string, { items?: string[]; next?: string; error?: string }>;
  takeLimit?: number;
  expect: { items: string[]; fetched: string[]; error: boolean };
}

describe("golden: paging", async () => {
  const { cases } = await load<{ cases: PagingCase[] }>("paging");
  test.each(cases)("$name", async (tc) => {
    // Arrange
    const fetched: string[] = [];
    const fetchPage = async (token: string) => {
      fetched.push(token);
      const p = tc.pages[token];
      if (p.error) throw new Error(p.error);
      return { items: p.items ?? [], nextPageToken: p.next ?? "" };
    };

    // Act
    const items: string[] = [];
    let failed = false;
    try {
      for await (const item of paginate(fetchPage)) {
        items.push(item);
        if (tc.takeLimit && items.length === tc.takeLimit) break;
      }
    } catch {
      failed = true;
    }

    // Assert
    expect({ items, fetched, error: failed }).toEqual(tc.expect);
  });
});

interface PollCase {
  name: string;
  intervalMs: number;
  doneValues: string[];
  steps: Array<{ value?: string; error?: string; code?: string }>;
  expect: { value: string | null; gets: number; error: boolean };
}

const rpcCodes: Record<string, Code> = {
  unavailable: Code.Unavailable,
  deadline_exceeded: Code.DeadlineExceeded,
  resource_exhausted: Code.ResourceExhausted,
  internal: Code.Internal,
};

describe("golden: poll", async () => {
  const { cases } = await load<{ cases: PollCase[] }>("poll");
  test.each(cases)("$name", async (tc) => {
    // Arrange
    let gets = 0;
    const get = async () => {
      const step = tc.steps[gets++];
      if (step.error && step.code) throw new ConnectError(step.error, rpcCodes[step.code]);
      if (step.error) throw new Error(step.error);
      return step.value as string;
    };

    // Act
    let value: string | null = null;
    let failed = false;
    try {
      value = await pollUntil(get, (v) => tc.doneValues.includes(v), { intervalMs: tc.intervalMs });
    } catch {
      failed = true;
    }

    // Assert
    expect(failed).toBe(tc.expect.error);
    expect(gets).toBe(tc.expect.gets);
    if (tc.expect.value !== null) expect(value).toBe(tc.expect.value);
  });
});

interface Resp {
  status?: number;
  json?: unknown;
}
interface ResolverCase {
  name: string;
  explicit?: { clientId: string; clientSecret: string };
  env?: Record<string, string>;
  wiTokenFile?: boolean;
  store?: Record<string, Record<string, unknown>> | null;
  profile?: string;
  responses?: { token?: Resp[]; exchange?: Resp[] };
  expect: {
    token?: string;
    error?: boolean;
    errorContains?: string;
    requests?: Array<{ path: string; form?: Record<string, string> }>;
    store?: Record<string, Record<string, unknown>>;
  };
}

const EXCHANGE_PATH = "/paas.iam.v1.IamWorkloadIdentityService/ExchangeWorkloadIdentityToken";

/** A fixture expiry of "+<n>s" means n seconds from now. */
function resolveRelativeExpiry(store: Record<string, Record<string, unknown>>) {
  return Object.fromEntries(
    Object.entries(store).map(([profile, entry]) => {
      const seconds = /^\+(\d+)s$/.exec(String(entry.expiry ?? ""))?.[1];
      return [
        profile,
        seconds ? { ...entry, expiry: new Date(Date.now() + Number(seconds) * 1000).toISOString() } : entry,
      ];
    }),
  );
}

describe("golden: resolver", async () => {
  const { cases } = await load<{ cases: ResolverCase[] }>("resolver");
  test.each(cases)("$name", async (tc) => {
    // Arrange
    const dir = await mkdtemp(join(tmpdir(), "golden-"));
    const requests: Array<{ path: string; form: Record<string, string> }> = [];
    const counts = new Map<string, number>();
    const fetchFn: FetchFn = async (input, init) => {
      const path = new URL(String(input)).pathname;
      requests.push({ path, form: Object.fromEntries(new URLSearchParams(String(init?.body ?? ""))) });
      const queue = (path === EXCHANGE_PATH ? tc.responses?.exchange : tc.responses?.token) ?? [];
      if (queue.length === 0) throw new Error(`unexpected request to ${path}`);
      const n = counts.get(path) ?? 0;
      counts.set(path, n + 1);
      const r = queue[Math.min(n, queue.length - 1)];
      return new Response(JSON.stringify(r.json ?? {}), { status: r.status ?? 200 });
    };
    const storePath = join(dir, "credentials.json");
    if (tc.store) await writeFile(storePath, JSON.stringify(resolveRelativeExpiry(tc.store)), { mode: 0o600 });
    let tokenFile = join(dir, "absent");
    if (tc.wiTokenFile) {
      tokenFile = join(dir, "wi-token");
      await writeFile(tokenFile, "proj");
    }
    const resolver = new Resolver({
      env: tc.env ?? {},
      profile: tc.profile,
      store: tc.store ? new Store(storePath) : undefined,
      serviceAccount: tc.explicit && { ...tc.explicit, tokenUrl: "https://h/token" },
      tokenUrl: "https://h/token",
      deviceFlowClientId: "cli",
      gatewayUrl: "https://gw",
      workloadIdentityTokenPath: tokenFile,
      fetch: fetchFn,
    });

    // Act
    const result = await resolver.token().then(
      (token) => ({ token }),
      (e: Error & { rawMessage?: string }) => ({ error: e.rawMessage ?? e.message }),
    );

    // Assert
    if (tc.expect.error) {
      expect(result).toHaveProperty("error");
      expect((result as { error: string }).error).toContain(tc.expect.errorContains);
    } else {
      expect(result).toEqual({ token: tc.expect.token });
    }
    if (tc.expect.requests) {
      expect(requests.map((r) => r.path)).toEqual(tc.expect.requests.map((r) => r.path));
      for (const [i, want] of tc.expect.requests.entries()) {
        expect(requests[i].form).toMatchObject(want.form ?? {});
      }
    }
    for (const [profile, fields] of Object.entries(tc.expect.store ?? {})) {
      const saved = JSON.parse(await readFile(storePath, "utf8"));
      expect(saved[profile]).toMatchObject(fields);
    }
  });
});
