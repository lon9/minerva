import { beforeEach, describe, expect, it } from "vitest";
import { setRuntimeConfig } from "../../lib/runtime-config";
import { getAuthConfig } from "./config";

describe("getAuthConfig", () => {
  beforeEach(() => {
    setRuntimeConfig({
      hydraPublicUrl: "https://hydra.example.com",
      hydraClientId: "web-console",
      redirectUri: "https://console.example.com/auth/callback",
      apiBaseUrl: "",
    });
  });

  it("reads the Hydra OAuth2 client settings from the runtime config", () => {
    const config = getAuthConfig();

    expect(config).toEqual({
      hydraPublicUrl: "https://hydra.example.com",
      clientId: "web-console",
      redirectUri: "https://console.example.com/auth/callback",
    });
  });

  it("passes hydraIssuer through when the runtime config sets one", () => {
    setRuntimeConfig({
      hydraPublicUrl: "http://localhost:4444",
      hydraIssuer: "https://hydra.internal:4444/",
      hydraClientId: "web-console",
      redirectUri: "https://console.example.com/auth/callback",
      apiBaseUrl: "",
    });

    expect(getAuthConfig().hydraIssuer).toBe("https://hydra.internal:4444/");
  });
});
