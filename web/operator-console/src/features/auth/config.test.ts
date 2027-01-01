import { beforeEach, describe, expect, it } from "vitest";
import { setRuntimeConfig } from "../../lib/runtime-config";
import { getAuthConfig } from "./config";

describe("getAuthConfig", () => {
  beforeEach(() => {
    setRuntimeConfig({
      hydraPublicUrl: "https://hydra.example.com",
      hydraClientId: "operator-console",
      redirectUri: "https://operator.example.com/auth/callback",
      apiBaseUrl: "",
      platformApiBaseUrl: "",
    });
  });

  it("reads the Hydra OAuth2 client settings from the runtime config", () => {
    const config = getAuthConfig();

    expect(config).toEqual({
      hydraPublicUrl: "https://hydra.example.com",
      clientId: "operator-console",
      redirectUri: "https://operator.example.com/auth/callback",
    });
  });

  it("passes hydraIssuer through when the runtime config sets one", () => {
    setRuntimeConfig({
      hydraPublicUrl: "http://localhost:4444",
      hydraIssuer: "https://hydra.internal:4444/",
      hydraClientId: "operator-console",
      redirectUri: "http://localhost:5174/auth/callback",
      apiBaseUrl: "",
      platformApiBaseUrl: "",
    });

    expect(getAuthConfig().hydraIssuer).toBe("https://hydra.internal:4444/");
  });
});
