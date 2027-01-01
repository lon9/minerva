import { describe, expect, it } from "vitest";
import { decodeCursor, encodeCursor, pagesToFetch } from "./release-cursor";

describe("release cursor", () => {
  it("asks every application for its first page when there is no cursor", () => {
    expect(pagesToFetch(["a", "b"], "")).toEqual([
      { applicationId: "a", pageToken: "" },
      { applicationId: "b", pageToken: "" },
    ]);
  });

  it("asks only the applications that still have a next page", () => {
    const token = encodeCursor({ b: "tok-b" });
    expect(pagesToFetch(["a", "b"], token)).toEqual([{ applicationId: "b", pageToken: "tok-b" }]);
  });

  it("encodes no cursor once no application has a next page", () => {
    expect(encodeCursor({})).toBe("");
  });

  it("treats a malformed cursor as exhausted instead of throwing", () => {
    expect(decodeCursor("not json")).toEqual({});
    expect(pagesToFetch(["a"], "not json")).toEqual([]);
  });
});
