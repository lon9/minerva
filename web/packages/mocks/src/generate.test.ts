import { create, fromJson, isMessage, toJson } from "@bufbuild/protobuf";
import { TimestampSchema } from "@bufbuild/protobuf/wkt";
import { describe, expect, it } from "vitest";
import { UserSchema } from "../../api-client/src/gen/paas/iam/v1/common_pb";
import { ListAllCustomDomainsRequestSchema } from "../../api-client/src/gen/paas/routing/v1/routing_platform_pb";
import { generateMessage } from "./generate";
import { allServices } from "./services";

const UUID = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/;

function findMethod(service: string, method: string) {
  const svc = allServices.find((s) => s.typeName === service);
  const m = svc?.methods.find((x) => x.name === method);
  if (!m) throw new Error(`${service}/${method} not found`);
  return m;
}

describe("generateMessage", () => {
  const listProjects = () => findMethod("paas.project.v1.ProjectService", "ListProjects");

  it("discovers every generated service", () => {
    expect(allServices.length).toBeGreaterThan(10);
  });

  it("is deterministic for the same seed", () => {
    const a = toJson(listProjects().output, generateMessage(listProjects().output, { seed: "x" }));
    const b = toJson(listProjects().output, generateMessage(listProjects().output, { seed: "x" }));
    expect(a).toEqual(b);
  });

  it("differs between seeds", () => {
    const a = toJson(listProjects().output, generateMessage(listProjects().output, { seed: "x" }));
    const b = toJson(listProjects().output, generateMessage(listProjects().output, { seed: "y" }));
    expect(a).not.toEqual(b);
  });

  it("fills *_id fields with UUIDs and other strings with <field>-N", () => {
    const json = JSON.stringify(toJson(listProjects().output, generateMessage(listProjects().output, { seed: "s" })));
    const ids = [...json.matchAll(/"organizationId":"([^"]*)"/g)].map((m) => m[1]);
    expect(ids.length).toBeGreaterThan(0);
    for (const id of ids) expect(id).toMatch(UUID);
    expect(json).toMatch(/"name":"name-\d+"/);
  });

  it("fills email and hostname fields in their real formats", () => {
    const user = generateMessage(UserSchema, { seed: "s" });
    expect(user.email).toMatch(/^[^@\s]+@[^@\s]+\.[a-z]+$/);
    const req = generateMessage(ListAllCustomDomainsRequestSchema, { seed: "s" });
    expect(req.hostname).toMatch(/^[a-z0-9-]+(\.[a-z0-9-]+)+$/);
  });

  it("stops recursing into nested messages at maxDepth", () => {
    const output = listProjects().output;
    const shallow = generateMessage(output, { seed: "s", maxDepth: 0 }) as unknown as Record<string, unknown[]>;
    const deep = generateMessage(output, { seed: "s" }) as unknown as Record<string, unknown[]>;
    expect(Object.values(shallow).find(Array.isArray)).toHaveLength(0);
    expect((Object.values(deep).find(Array.isArray) as unknown[]).length).toBeGreaterThan(0);
  });

  it("repeats list fields 2 to 3 times", () => {
    const msg = generateMessage(listProjects().output, { seed: "s" }) as unknown as Record<string, unknown[]>;
    const list = Object.values(msg).find(Array.isArray) as unknown[];
    expect(list.length).toBeGreaterThanOrEqual(2);
    expect(list.length).toBeLessThanOrEqual(3);
  });

  it("never picks the UNSPECIFIED (0) enum value", () => {
    for (const svc of allServices) {
      for (const m of svc.methods) {
        const json = JSON.stringify(toJson(m.output, generateMessage(m.output, { seed: m.name })));
        expect(json, `${svc.typeName}/${m.name}`).not.toMatch(/_UNSPECIFIED"/);
      }
    }
  });

  it("uses a fixed timestamp", () => {
    const ts = generateMessage(TimestampSchema, { seed: "t" });
    expect(isMessage(ts, TimestampSchema)).toBe(true);
    expect(ts.seconds).toBe(create(TimestampSchema, { seconds: ts.seconds }).seconds);
    expect(Number(ts.seconds)).toBeGreaterThan(1_700_000_000);
  });

  it("round-trips every response and request of every method through JSON", () => {
    for (const svc of allServices) {
      for (const m of svc.methods) {
        for (const desc of [m.input, m.output]) {
          const label = `${svc.typeName}/${m.name} ${desc.typeName}`;
          const msg = generateMessage(desc, { seed: m.name });
          const json = toJson(desc, msg);
          expect(() => fromJson(desc, json), label).not.toThrow();
        }
      }
    }
  });
});
