import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { getRuntimeConfig, loadRuntimeConfig, setRuntimeConfig } from "./runtime-config";

function jsonResponse(body: unknown, ok = true): Response {
  return {
    ok,
    json: () => Promise.resolve(body),
  } as unknown as Response;
}

describe("loadRuntimeConfig", () => {
  let fetchMock: ReturnType<typeof vi.fn>;

  beforeEach(() => {
    fetchMock = vi.fn();
    globalThis.fetch = fetchMock as unknown as typeof fetch;
  });

  afterEach(() => {
    vi.clearAllMocks();
  });

  it("returns the config from /config.json when it has all required fields", async () => {
    const injected = {
      hydraPublicUrl: "https://hydra.example.com",
      hydraClientId: "operator-console",
      redirectUri: "https://operator.example.com/auth/callback",
      apiBaseUrl: "",
      platformApiBaseUrl: "",
    };
    fetchMock.mockResolvedValueOnce(jsonResponse(injected));

    const config = await loadRuntimeConfig();

    expect(fetchMock).toHaveBeenCalledWith("/config.json");
    expect(config).toEqual(injected);
  });

  it("falls back to Vite env vars when the response is not ok (e.g. 404 in local dev)", async () => {
    fetchMock.mockResolvedValueOnce(jsonResponse({}, false));

    const config = await loadRuntimeConfig();

    expect(config).toEqual({
      hydraPublicUrl: import.meta.env.VITE_HYDRA_PUBLIC_URL,
      hydraClientId: import.meta.env.VITE_HYDRA_CLIENT_ID,
      redirectUri: import.meta.env.VITE_WEB_CONSOLE_REDIRECT_URI,
      apiBaseUrl: import.meta.env.VITE_API_BASE_URL || "",
      platformApiBaseUrl: import.meta.env.VITE_PLATFORM_API_BASE_URL || "",
    });
  });

  it("falls back to Vite env vars when fetch rejects (network error)", async () => {
    fetchMock.mockRejectedValueOnce(new Error("network down"));

    const config = await loadRuntimeConfig();

    expect(config.hydraPublicUrl).toBe(import.meta.env.VITE_HYDRA_PUBLIC_URL);
  });

  it("falls back to Vite env vars when the response body is not valid JSON", async () => {
    fetchMock.mockResolvedValueOnce({
      ok: true,
      json: () => Promise.reject(new SyntaxError("Unexpected token < in JSON")),
    } as unknown as Response);

    const config = await loadRuntimeConfig();

    expect(config.hydraPublicUrl).toBe(import.meta.env.VITE_HYDRA_PUBLIC_URL);
  });

  it("falls back to Vite env vars when required fields are missing from the JSON", async () => {
    fetchMock.mockResolvedValueOnce(jsonResponse({ hydraPublicUrl: "https://hydra.example.com" }));

    const config = await loadRuntimeConfig();

    expect(config).toEqual({
      hydraPublicUrl: import.meta.env.VITE_HYDRA_PUBLIC_URL,
      hydraClientId: import.meta.env.VITE_HYDRA_CLIENT_ID,
      redirectUri: import.meta.env.VITE_WEB_CONSOLE_REDIRECT_URI,
      apiBaseUrl: import.meta.env.VITE_API_BASE_URL || "",
      platformApiBaseUrl: import.meta.env.VITE_PLATFORM_API_BASE_URL || "",
    });
  });
});

describe("getRuntimeConfig / setRuntimeConfig", () => {
  it("throws a clear error when accessed before setRuntimeConfig is called", () => {
    expect(() => getRuntimeConfig()).toThrow(/before/i);
  });

  it("returns the value passed to setRuntimeConfig", () => {
    const config = {
      hydraPublicUrl: "https://hydra.example.com",
      hydraClientId: "operator-console",
      redirectUri: "https://operator.example.com/auth/callback",
      apiBaseUrl: "",
      platformApiBaseUrl: "",
    };

    setRuntimeConfig(config);

    expect(getRuntimeConfig()).toEqual(config);
  });
});
