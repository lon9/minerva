import { jwtVerify } from "jose";
import { afterEach, beforeEach, describe, expect, it, type Mock, vi } from "vitest";
import { handleCallback } from "./callback";
import { InMemoryTokenStore } from "./token-store";

vi.mock("jose", () => ({
  createRemoteJWKSet: vi.fn(() => "mock-jwks"),
  jwtVerify: vi.fn(),
}));

const mockedJwtVerify = vi.mocked(jwtVerify);

describe("handleCallback", () => {
  let tokenStore: InMemoryTokenStore;
  let fetchMock: Mock<typeof fetch>;

  beforeEach(() => {
    tokenStore = new InMemoryTokenStore();
    fetchMock = vi.fn();
    globalThis.fetch = fetchMock;

    Object.defineProperty(window, "location", {
      value: { search: "" },
      writable: true,
    });

    // Clear sessionStorage before each test
    sessionStorage.clear();
  });

  afterEach(() => {
    vi.clearAllMocks();
  });

  it("aborts with error when state is missing from URL", async () => {
    Object.defineProperty(window, "location", {
      value: { search: "?code=auth-code" },
      writable: true,
    });

    sessionStorage.setItem("auth_state", "expected-state");
    sessionStorage.setItem("auth_code_verifier", "verifier");
    sessionStorage.setItem("auth_nonce", "nonce");
    sessionStorage.setItem("auth_original_path", "/");

    const options = {
      hydraPublicUrl: "http://localhost:4444",
      clientId: "web-console",
      redirectUri: "https://console.example/auth/callback",
      tokenStore,
    };

    await expect(handleCallback(options)).rejects.toThrow("State parameter missing");
  });

  it("aborts with error when state does not match", async () => {
    Object.defineProperty(window, "location", {
      value: { search: "?code=auth-code&state=wrong-state" },
      writable: true,
    });

    sessionStorage.setItem("auth_state", "expected-state");
    sessionStorage.setItem("auth_code_verifier", "verifier");
    sessionStorage.setItem("auth_nonce", "nonce");
    sessionStorage.setItem("auth_original_path", "/");

    const options = {
      hydraPublicUrl: "http://localhost:4444",
      clientId: "web-console",
      redirectUri: "https://console.example/auth/callback",
      tokenStore,
    };

    await expect(handleCallback(options)).rejects.toThrow("State mismatch");
  });

  it("clears sessionStorage on state mismatch", async () => {
    Object.defineProperty(window, "location", {
      value: { search: "?code=auth-code&state=wrong-state" },
      writable: true,
    });

    sessionStorage.setItem("auth_state", "expected-state");
    sessionStorage.setItem("auth_code_verifier", "verifier");
    sessionStorage.setItem("auth_nonce", "nonce");
    sessionStorage.setItem("auth_original_path", "/");

    const options = {
      hydraPublicUrl: "http://localhost:4444",
      clientId: "web-console",
      redirectUri: "https://console.example/auth/callback",
      tokenStore,
    };

    await expect(handleCallback(options)).rejects.toThrow();

    // Verify sessionStorage was cleared (to prevent replay)
    expect(sessionStorage.getItem("auth_state")).toBeNull();
    expect(sessionStorage.getItem("auth_code_verifier")).toBeNull();
  });

  it("rejects when the ID token verification fails (e.g. bad signature)", async () => {
    Object.defineProperty(window, "location", {
      value: { search: "?code=auth-code&state=correct-state" },
      writable: true,
    });

    sessionStorage.setItem("auth_state", "correct-state");
    sessionStorage.setItem("auth_code_verifier", "test-verifier");
    sessionStorage.setItem("auth_nonce", "test-nonce");
    sessionStorage.setItem("auth_original_path", "/iam/groups");

    fetchMock.mockResolvedValueOnce({
      ok: true,
      json: async () => ({
        access_token: "access-token-123",
        refresh_token: "refresh-token-456",
        id_token: "header.payload.signature",
        expires_in: 600,
      }),
    } as Response);

    mockedJwtVerify.mockRejectedValueOnce(new Error("signature verification failed"));

    const options = {
      hydraPublicUrl: "http://localhost:4444",
      clientId: "web-console",
      redirectUri: "https://console.example/auth/callback",
      tokenStore,
    };

    await expect(handleCallback(options)).rejects.toThrow("ID token verification failed");
  });

  it("returns the validated redirect path and current user, and stores tokens, on success", async () => {
    Object.defineProperty(window, "location", {
      value: { search: "?code=auth-code&state=correct-state" },
      writable: true,
    });

    sessionStorage.setItem("auth_state", "correct-state");
    sessionStorage.setItem("auth_code_verifier", "test-verifier");
    sessionStorage.setItem("auth_nonce", "test-nonce");
    sessionStorage.setItem("auth_original_path", "/iam/groups");

    fetchMock.mockResolvedValueOnce({
      ok: true,
      json: async () => ({
        access_token: "access-token-123",
        refresh_token: "refresh-token-456",
        id_token: "header.payload.signature",
        expires_in: 600,
      }),
    } as Response);

    mockedJwtVerify.mockResolvedValueOnce({
      payload: {
        iss: "http://localhost:4444",
        aud: "web-console",
        exp: 9999999999,
        nonce: "test-nonce",
        sub: "user-123",
        email: "test@example.com",
      },
    } as any);

    const options = {
      hydraPublicUrl: "http://localhost:4444",
      clientId: "web-console",
      redirectUri: "https://console.example/auth/callback",
      tokenStore,
    };

    const result = await handleCallback(options);

    expect(result).toEqual({
      redirectPath: "/iam/groups",
      currentUser: { id: "user-123", email: "test@example.com" },
    });
    expect(tokenStore.getAccessToken()).toBe("access-token-123");
    expect(tokenStore.getRefreshToken()).toBe("refresh-token-456");

    // sessionStorage cleared after successful validation, to prevent replay
    expect(sessionStorage.getItem("auth_state")).toBeNull();
    expect(sessionStorage.getItem("auth_code_verifier")).toBeNull();
  });

  it("sends redirect_uri in the token exchange request, matching the authorize request", async () => {
    // RFC 6749 4.1.3: redirect_uri is REQUIRED in the token request if it
    // was included in the authorization request (login.ts always includes
    // it) and must match exactly. Hydra enforces this - a real Hydra
    // container rejects a token exchange missing it with invalid_grant
    // ("does not match the redirection URI used in the authorization
    // request"), caught by the Phase 6 Playwright E2E suite
    // (web/e2e/tests/console-flow.spec.ts).
    Object.defineProperty(window, "location", {
      value: { search: "?code=auth-code&state=correct-state" },
      writable: true,
    });

    sessionStorage.setItem("auth_state", "correct-state");
    sessionStorage.setItem("auth_code_verifier", "test-verifier");
    sessionStorage.setItem("auth_nonce", "test-nonce");
    sessionStorage.setItem("auth_original_path", "/");

    fetchMock.mockResolvedValueOnce({
      ok: true,
      json: async () => ({
        access_token: "access-token-123",
        refresh_token: "refresh-token-456",
        id_token: "header.payload.signature",
        expires_in: 600,
      }),
    } as Response);

    mockedJwtVerify.mockResolvedValueOnce({
      payload: {
        iss: "http://localhost:4444",
        aud: "web-console",
        exp: 9999999999,
        nonce: "test-nonce",
        sub: "user-123",
        email: "test@example.com",
      },
    } as any);

    const options = {
      hydraPublicUrl: "http://localhost:4444",
      clientId: "web-console",
      redirectUri: "https://console.example/auth/callback",
      tokenStore,
    };

    await handleCallback(options);

    const [, requestInit] = fetchMock.mock.calls[0] as [string, RequestInit];
    const body = new URLSearchParams(requestInit.body as string);
    expect(body.get("redirect_uri")).toBe("https://console.example/auth/callback");
  });

  it("accepts an ID token whose iss claim has a trailing slash Hydra added, even if hydraPublicUrl doesn't", async () => {
    // A real Ory Hydra container emits `iss` exactly as configured in
    // urls.self.issuer, which operators may set with or without a trailing
    // slash (both are common in Hydra's own docs/tutorials). hydraPublicUrl
    // here is used to build request URLs like `${hydraPublicUrl}/oauth2/auth`
    // (no trailing slash wanted) - jose's exact-string issuer check must
    // still accept the deployment adding one, caught by the Phase 6
    // Playwright E2E suite failing with "unexpected iss claim value"
    // against a real Hydra container configured with a trailing-slash
    // issuer (web/e2e/tests/console-flow.spec.ts).
    Object.defineProperty(window, "location", {
      value: { search: "?code=auth-code&state=correct-state" },
      writable: true,
    });

    sessionStorage.setItem("auth_state", "correct-state");
    sessionStorage.setItem("auth_code_verifier", "test-verifier");
    sessionStorage.setItem("auth_nonce", "test-nonce");
    sessionStorage.setItem("auth_original_path", "/");

    fetchMock.mockResolvedValueOnce({
      ok: true,
      json: async () => ({
        access_token: "access-token-123",
        refresh_token: "refresh-token-456",
        id_token: "header.payload.signature",
        expires_in: 600,
      }),
    } as Response);

    mockedJwtVerify.mockResolvedValueOnce({
      payload: {
        iss: "http://localhost:4444/",
        aud: "web-console",
        exp: 9999999999,
        nonce: "test-nonce",
        sub: "user-123",
        email: "test@example.com",
      },
    } as any);

    await handleCallback({
      hydraPublicUrl: "http://localhost:4444",
      clientId: "web-console",
      redirectUri: "https://console.example/auth/callback",
      tokenStore,
    });

    const verifyOptions = mockedJwtVerify.mock.calls[0][2] as { issuer?: string | string[] };
    const acceptedIssuers = ([] as string[]).concat(verifyOptions.issuer ?? []);
    expect(acceptedIssuers).toContain("http://localhost:4444/");
  });

  it("verifies the ID token against hydraIssuer when the browser-facing URL is not the issuer", async () => {
    // A deployment whose Hydra issuer is a cluster-internal https name reaches
    // Hydra from the browser through a different URL (hydraPublicUrl). The `iss`
    // claim is the issuer, so it must be checked against that, while requests
    // (token endpoint, JWKS) still go to hydraPublicUrl.
    Object.defineProperty(window, "location", {
      value: { search: "?code=auth-code&state=correct-state" },
      writable: true,
    });
    sessionStorage.setItem("auth_state", "correct-state");
    sessionStorage.setItem("auth_code_verifier", "test-verifier");
    sessionStorage.setItem("auth_nonce", "test-nonce");
    sessionStorage.setItem("auth_original_path", "/");
    fetchMock.mockResolvedValueOnce({
      ok: true,
      json: async () => ({
        access_token: "access-token-123",
        refresh_token: "refresh-token-456",
        id_token: "header.payload.signature",
        expires_in: 600,
      }),
    } as Response);
    mockedJwtVerify.mockResolvedValueOnce({
      payload: {
        iss: "https://hydra.internal:4444/",
        aud: "web-console",
        exp: 9999999999,
        nonce: "test-nonce",
        sub: "user-123",
        email: "test@example.com",
      },
    } as any);

    await handleCallback({
      hydraPublicUrl: "http://localhost:4444",
      hydraIssuer: "https://hydra.internal:4444/",
      clientId: "web-console",
      redirectUri: "https://console.example/auth/callback",
      tokenStore,
    });

    const verifyOptions = mockedJwtVerify.mock.calls[0][2] as { issuer?: string | string[] };
    const acceptedIssuers = ([] as string[]).concat(verifyOptions.issuer ?? []);
    expect(acceptedIssuers).toContain("https://hydra.internal:4444/");
    expect(acceptedIssuers).not.toContain("http://localhost:4444");
    expect(fetchMock.mock.calls[0][0]).toBe("http://localhost:4444/oauth2/token");
  });

  it("rejects when the nonce in the ID token does not match the saved nonce", async () => {
    Object.defineProperty(window, "location", {
      value: { search: "?code=auth-code&state=correct-state" },
      writable: true,
    });

    sessionStorage.setItem("auth_state", "correct-state");
    sessionStorage.setItem("auth_code_verifier", "test-verifier");
    sessionStorage.setItem("auth_nonce", "expected-nonce");
    sessionStorage.setItem("auth_original_path", "/");

    fetchMock.mockResolvedValueOnce({
      ok: true,
      json: async () => ({
        access_token: "access-token-123",
        refresh_token: "refresh-token-456",
        id_token: "header.payload.signature",
        expires_in: 600,
      }),
    } as Response);

    mockedJwtVerify.mockResolvedValueOnce({
      payload: {
        iss: "http://localhost:4444",
        aud: "web-console",
        exp: 9999999999,
        nonce: "wrong-nonce",
        sub: "user-123",
        email: "test@example.com",
      },
    } as any);

    const options = {
      hydraPublicUrl: "http://localhost:4444",
      clientId: "web-console",
      redirectUri: "https://console.example/auth/callback",
      tokenStore,
    };

    await expect(handleCallback(options)).rejects.toThrow("Nonce mismatch");
  });
});
