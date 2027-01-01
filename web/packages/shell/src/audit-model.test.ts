import { ActorType, Outcome } from "@minerva/api-client";
import { describe, expect, it } from "vitest";
import {
  actorTypeFromParam,
  actorTypeToParam,
  outcomeFromParam,
  outcomeToParam,
  timestampFromDateInput,
} from "./audit-model";

describe("audit URL params", () => {
  it("round-trips readable names for the actor type and outcome", () => {
    expect(actorTypeFromParam("serviceAccount")).toBe(ActorType.SERVICE_ACCOUNT);
    expect(actorTypeToParam(ActorType.OPERATOR)).toBe("operator");
    expect(outcomeFromParam("denied")).toBe(Outcome.DENIED);
    expect(outcomeToParam(Outcome.ERROR)).toBe("error");
  });

  it("treats an unknown value as no filter", () => {
    expect(actorTypeFromParam("bogus")).toBe(ActorType.UNSPECIFIED);
    expect(outcomeFromParam("bogus")).toBe(Outcome.UNSPECIFIED);
    expect(actorTypeToParam(ActorType.UNSPECIFIED)).toBe("");
  });
});

describe("timestampFromDateInput", () => {
  it("is undefined for an empty or invalid date", () => {
    expect(timestampFromDateInput("")).toBeUndefined();
    expect(timestampFromDateInput("not-a-date")).toBeUndefined();
  });

  it("is the start of the given day in seconds", () => {
    expect(timestampFromDateInput("2026-10-23")?.seconds).toBe(
      BigInt(Math.floor(new Date("2026-10-23").getTime() / 1000)),
    );
  });
});
