import { mkdtemp, readFile, rm, writeFile } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { describe, expect, test } from "vitest";
import { WorkloadIdentity } from "./auth/workloadidentity.js";

// Golden fixture shared with the other SDK languages (sdk/testdata/workloadidentity.json,
// docs/design/sdk-common-behavior.md section 5).
interface Step {
  advanceSeconds?: number;
  tokenFile?: string | null;
  response?: { status?: number; json?: unknown };
  expect: { token?: string; error?: boolean; errorContains?: string; exchanged: string[] };
}

const { cases } = JSON.parse(
  await readFile(new URL("../../testdata/workloadidentity.json", import.meta.url), "utf8"),
) as { cases: Array<{ name: string; steps: Step[] }> };

describe("golden: workload identity", () => {
  test.each(cases)("$name", async (tc) => {
    // Arrange
    const dir = await mkdtemp(join(tmpdir(), "wi-golden-"));
    const path = join(dir, "token");
    let clock = 1_000_000_000;
    let exchanged: string[] = [];
    let response: Step["response"] = {};
    const fetchFn = (async (_url: unknown, init?: RequestInit) => {
      exchanged.push((JSON.parse(String(init?.body)) as { projectedToken: string }).projectedToken);
      return new Response(response?.json === undefined ? "" : JSON.stringify(response.json), {
        status: response?.status ?? 200,
      });
    }) as typeof fetch;
    const wi = new WorkloadIdentity("http://gateway.test", path, { fetch: fetchFn, now: () => clock });

    try {
      for (const [i, step] of tc.steps.entries()) {
        clock += (step.advanceSeconds ?? 0) * 1000;
        if (step.tokenFile === null) await rm(path, { force: true });
        else if (step.tokenFile !== undefined) await writeFile(path, step.tokenFile);
        exchanged = [];
        response = step.response ?? {};

        // Act
        const result = await wi.token().then(
          (token) => ({ token }),
          (e: unknown) => ({ error: e instanceof Error ? e.message : String(e) }),
        );

        // Assert
        if (step.expect.error) {
          expect(result, `step ${i}`).toHaveProperty("error");
          expect((result as { error: string }).error, `step ${i}`).toContain(step.expect.errorContains);
        } else {
          expect(result, `step ${i}`).toEqual({ token: step.expect.token });
        }
        expect(exchanged, `step ${i} exchanged`).toEqual(step.expect.exchanged);
      }
    } finally {
      await rm(dir, { recursive: true, force: true });
    }
  });
});
