import { readdirSync, readFileSync, statSync } from "node:fs";
import { join } from "node:path";
import { describe, expect, test } from "vitest";

// Cross-language drift guard (Phase 7): every RPC of every paas service is wrapped under
// src/services, unless sdk/testdata/rpc-coverage.json excludes it with a reason. Mirrors
// sdk/go/rpc_coverage_test.go; sdk/python/tests/test_rpccoverage.py reads the same fixture.
interface Fixture {
  excludedServices: Record<string, string>;
  excludedRpcs: Record<string, string>;
}
interface ServiceDesc {
  typeName: string;
  methods: { name: string; localName: string }[];
}

const SRC = new URL(".", import.meta.url).pathname;
const fixture = JSON.parse(
  readFileSync(new URL("../../testdata/rpc-coverage.json", import.meta.url), "utf8"),
) as Fixture;

function walk(dir: string): string[] {
  return readdirSync(dir).flatMap((name) => {
    const p = join(dir, name);
    return statSync(p).isDirectory() ? walk(p) : [p];
  });
}

function isServiceDesc(v: unknown): v is ServiceDesc {
  return typeof v === "object" && v !== null && "typeName" in v && "methods" in v;
}

async function allServices(): Promise<ServiceDesc[]> {
  const files = walk(join(SRC, "gen")).filter((f) => f.endsWith("_pb.ts"));
  const modules = await Promise.all(files.map((f) => import(f) as Promise<Record<string, unknown>>));
  return modules.flatMap((m) => Object.values(m)).filter(isServiceDesc);
}

describe("SDK RPC coverage", async () => {
  const services = await allServices();
  const wrapperSource = walk(join(SRC, "services"))
    .filter((f) => f.endsWith(".ts") && !f.endsWith(".test.ts") && !f.endsWith("testserver.ts"))
    .map((f) => readFileSync(f, "utf8"))
    .join("\n");

  test("finds the generated services", () => {
    expect(services.length).toBeGreaterThan(30);
  });

  test("every RPC of every non-excluded service has a wrapper", () => {
    // Arrange / Act
    const missing: string[] = [];
    for (const svc of services) {
      if (svc.typeName in fixture.excludedServices) continue;
      for (const rpc of svc.methods) {
        if (`${svc.typeName}/${rpc.name}` in fixture.excludedRpcs) continue;
        if (!new RegExp(`\\.${rpc.localName}\\b`).test(wrapperSource)) missing.push(`${svc.typeName}/${rpc.name}`);
      }
    }

    // Assert
    expect(missing.sort()).toEqual([]);
  });

  test("the exclusion lists name only services and RPCs that exist", () => {
    // Arrange
    const names = new Set(services.map((s) => s.typeName));
    const rpcs = new Set(services.flatMap((s) => s.methods.map((m) => `${s.typeName}/${m.name}`)));

    // Act / Assert
    expect(Object.keys(fixture.excludedServices).filter((n) => !names.has(n))).toEqual([]);
    expect(Object.keys(fixture.excludedRpcs).filter((n) => !rpcs.has(n))).toEqual([]);
  });
});
