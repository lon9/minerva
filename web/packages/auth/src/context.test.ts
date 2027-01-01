import { describe, expect, it } from "vitest";
import { createAuthContext } from "./context";

describe("createAuthContext", () => {
  it("returns a React Context", () => {
    const context = createAuthContext();
    expect(context).toBeDefined();
    expect(context.Provider).toBeDefined();
  });

  it("exposes a Consumer", () => {
    const context = createAuthContext();
    expect(context.Consumer).toBeDefined();
  });
});
