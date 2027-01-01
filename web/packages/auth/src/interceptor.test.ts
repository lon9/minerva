import { Code, ConnectError } from "@connectrpc/connect";
import { beforeEach, describe, expect, it, type Mock, vi } from "vitest";
import { type AuthInterceptorOptions, createAuthInterceptor } from "./interceptor";

function fakeRequest(): { header: Headers } {
  return { header: new Headers() };
}

describe("createAuthInterceptor", () => {
  let getAccessTokenMock: Mock<AuthInterceptorOptions["getAccessToken"]>;
  let getRefreshTokenMock: Mock<AuthInterceptorOptions["getRefreshToken"]>;
  let getExpiresAtMock: Mock<AuthInterceptorOptions["getExpiresAt"]>;
  let refreshTokensMock: Mock<AuthInterceptorOptions["refreshTokens"]>;

  beforeEach(() => {
    getAccessTokenMock = vi.fn(() => "access-token-123");
    getRefreshTokenMock = vi.fn(() => "refresh-token-456");
    // Plenty of time left by default so existing/unrelated cases don't
    // accidentally trip the proactive-refresh path below.
    getExpiresAtMock = vi.fn(() => Math.floor(Date.now() / 1000) + 600);
    refreshTokensMock = vi.fn(async () => ({
      accessToken: "new-access-token",
      refreshToken: "new-refresh-token",
      idToken: "new-id-token",
      expiresAt: Math.floor(Date.now() / 1000) + 600,
    }));
  });

  it("returns a function (Connect Interceptor)", () => {
    const interceptor = createAuthInterceptor({
      getAccessToken: getAccessTokenMock,
      getRefreshToken: getRefreshTokenMock,
      getExpiresAt: getExpiresAtMock,
      refreshTokens: refreshTokensMock,
    });

    expect(interceptor).toBeDefined();
    expect(typeof interceptor).toBe("function");
  });

  it("attaches the current access token as a Bearer Authorization header", async () => {
    const interceptor = createAuthInterceptor({
      getAccessToken: getAccessTokenMock,
      getRefreshToken: getRefreshTokenMock,
      getExpiresAt: getExpiresAtMock,
      refreshTokens: refreshTokensMock,
    });

    const next = vi.fn(async (req: { header: Headers }) => ({ header: req.header, message: "ok" }));
    const req = fakeRequest();

    await interceptor(next as never)(req as never);

    expect(req.header.get("Authorization")).toBe("Bearer access-token-123");
    expect(next).toHaveBeenCalledOnce();
  });

  it("returns the response unchanged and never calls refreshTokens when the call succeeds", async () => {
    const interceptor = createAuthInterceptor({
      getAccessToken: getAccessTokenMock,
      getRefreshToken: getRefreshTokenMock,
      getExpiresAt: getExpiresAtMock,
      refreshTokens: refreshTokensMock,
    });

    const next = vi.fn(async () => ({ message: "ok" }));

    const response = await interceptor(next as never)(fakeRequest() as never);

    expect(response).toEqual({ message: "ok" });
    expect(refreshTokensMock).not.toHaveBeenCalled();
  });

  it("refreshes the token and retries once when the call fails with unauthenticated", async () => {
    const interceptor = createAuthInterceptor({
      getAccessToken: getAccessTokenMock,
      getRefreshToken: getRefreshTokenMock,
      getExpiresAt: getExpiresAtMock,
      refreshTokens: refreshTokensMock,
    });

    const next = vi
      .fn()
      .mockRejectedValueOnce(new ConnectError("unauthenticated", Code.Unauthenticated))
      .mockResolvedValueOnce({ message: "ok-after-retry" });

    const req = fakeRequest();
    const response = await interceptor(next)(req as never);

    expect(refreshTokensMock).toHaveBeenCalledOnce();
    expect(next).toHaveBeenCalledTimes(2);
    expect(req.header.get("Authorization")).toBe("Bearer new-access-token");
    expect(response).toEqual({ message: "ok-after-retry" });
  });

  it("retries at most once per request instead of looping when the retry also fails", async () => {
    const interceptor = createAuthInterceptor({
      getAccessToken: getAccessTokenMock,
      getRefreshToken: getRefreshTokenMock,
      getExpiresAt: getExpiresAtMock,
      refreshTokens: refreshTokensMock,
    });

    const persistentError = new ConnectError("still unauthenticated", Code.Unauthenticated);
    const next = vi.fn().mockRejectedValue(persistentError);

    await expect(interceptor(next)(fakeRequest() as never)).rejects.toBe(persistentError);

    expect(refreshTokensMock).toHaveBeenCalledOnce();
    expect(next).toHaveBeenCalledTimes(2);
  });

  it("does not call refreshTokens or retry for non-authentication errors", async () => {
    const interceptor = createAuthInterceptor({
      getAccessToken: getAccessTokenMock,
      getRefreshToken: getRefreshTokenMock,
      getExpiresAt: getExpiresAtMock,
      refreshTokens: refreshTokensMock,
    });

    const permissionError = new ConnectError("nope", Code.PermissionDenied);
    const next = vi.fn().mockRejectedValue(permissionError);

    await expect(interceptor(next)(fakeRequest() as never)).rejects.toBe(permissionError);

    expect(refreshTokensMock).not.toHaveBeenCalled();
    expect(next).toHaveBeenCalledOnce();
  });

  it("propagates the original unauthenticated error without calling refreshTokens when there is no refresh token", async () => {
    getRefreshTokenMock.mockReturnValue(null);

    const interceptor = createAuthInterceptor({
      getAccessToken: getAccessTokenMock,
      getRefreshToken: getRefreshTokenMock,
      getExpiresAt: getExpiresAtMock,
      refreshTokens: refreshTokensMock,
    });

    const authError = new ConnectError("unauthenticated", Code.Unauthenticated);
    const next = vi.fn().mockRejectedValue(authError);

    await expect(interceptor(next)(fakeRequest() as never)).rejects.toBe(authError);

    expect(refreshTokensMock).not.toHaveBeenCalled();
    expect(next).toHaveBeenCalledOnce();
  });

  it("single-flights concurrent refreshes: parallel unauthenticated responses trigger only one refreshTokens call", async () => {
    let releaseRefresh!: () => void;
    refreshTokensMock.mockImplementation(
      () =>
        new Promise((resolve) => {
          releaseRefresh = () =>
            resolve({
              accessToken: "new-access-token",
              refreshToken: "new-refresh-token",
              idToken: "new-id-token",
              expiresAt: Math.floor(Date.now() / 1000) + 600,
            });
        }),
    );

    const interceptor = createAuthInterceptor({
      getAccessToken: getAccessTokenMock,
      getRefreshToken: getRefreshTokenMock,
      getExpiresAt: getExpiresAtMock,
      refreshTokens: refreshTokensMock,
    });

    const makeNext = () =>
      vi
        .fn()
        .mockRejectedValueOnce(new ConnectError("unauthenticated", Code.Unauthenticated))
        .mockResolvedValueOnce({ message: "ok" });

    const nextA = makeNext();
    const nextB = makeNext();

    const callA = interceptor(nextA)(fakeRequest() as never);
    const callB = interceptor(nextB)(fakeRequest() as never);

    // Let both requests reach the point where they've triggered a refresh.
    await Promise.resolve();
    await Promise.resolve();
    releaseRefresh();

    await Promise.all([callA, callB]);

    expect(refreshTokensMock).toHaveBeenCalledOnce();
  });

  it("proactively refreshes the token before sending when the access token is expiring soon", async () => {
    // Arrange
    getExpiresAtMock.mockReturnValue(Math.floor(Date.now() / 1000) + 10);
    const interceptor = createAuthInterceptor({
      getAccessToken: getAccessTokenMock,
      getRefreshToken: getRefreshTokenMock,
      getExpiresAt: getExpiresAtMock,
      refreshTokens: refreshTokensMock,
    });
    const next = vi.fn(async (req: { header: Headers }) => ({ header: req.header, message: "ok" }));
    const req = fakeRequest();

    // Act
    await interceptor(next as never)(req as never);

    // Assert
    expect(refreshTokensMock).toHaveBeenCalledOnce();
    expect(req.header.get("Authorization")).toBe("Bearer new-access-token");
    expect(next).toHaveBeenCalledOnce();
  });

  it("does not proactively refresh when the access token has plenty of time before expiry", async () => {
    // Arrange
    getExpiresAtMock.mockReturnValue(Math.floor(Date.now() / 1000) + 600);
    const interceptor = createAuthInterceptor({
      getAccessToken: getAccessTokenMock,
      getRefreshToken: getRefreshTokenMock,
      getExpiresAt: getExpiresAtMock,
      refreshTokens: refreshTokensMock,
    });
    const next = vi.fn(async (req: { header: Headers }) => ({ header: req.header, message: "ok" }));
    const req = fakeRequest();

    // Act
    await interceptor(next as never)(req as never);

    // Assert
    expect(refreshTokensMock).not.toHaveBeenCalled();
    expect(req.header.get("Authorization")).toBe("Bearer access-token-123");
  });

  it("does not proactively refresh when expiresAt is unknown", async () => {
    // Arrange
    getExpiresAtMock.mockReturnValue(null);
    const interceptor = createAuthInterceptor({
      getAccessToken: getAccessTokenMock,
      getRefreshToken: getRefreshTokenMock,
      getExpiresAt: getExpiresAtMock,
      refreshTokens: refreshTokensMock,
    });
    const next = vi.fn(async (req: { header: Headers }) => ({ header: req.header, message: "ok" }));
    const req = fakeRequest();

    // Act
    await interceptor(next as never)(req as never);

    // Assert
    expect(refreshTokensMock).not.toHaveBeenCalled();
    expect(req.header.get("Authorization")).toBe("Bearer access-token-123");
  });

  it("does not proactively refresh when there is no refresh token available, even if the access token is expiring soon", async () => {
    // Arrange
    getRefreshTokenMock.mockReturnValue(null);
    getExpiresAtMock.mockReturnValue(Math.floor(Date.now() / 1000) + 10);
    const interceptor = createAuthInterceptor({
      getAccessToken: getAccessTokenMock,
      getRefreshToken: getRefreshTokenMock,
      getExpiresAt: getExpiresAtMock,
      refreshTokens: refreshTokensMock,
    });
    const next = vi.fn(async (req: { header: Headers }) => ({ header: req.header, message: "ok" }));
    const req = fakeRequest();

    // Act
    await interceptor(next as never)(req as never);

    // Assert
    expect(refreshTokensMock).not.toHaveBeenCalled();
    expect(req.header.get("Authorization")).toBe("Bearer access-token-123");
    expect(next).toHaveBeenCalledOnce();
  });

  it("single-flights concurrent proactive refreshes: parallel requests near expiry trigger only one refreshTokens call", async () => {
    // Arrange
    getExpiresAtMock.mockReturnValue(Math.floor(Date.now() / 1000) + 10);
    let releaseRefresh!: () => void;
    refreshTokensMock.mockImplementation(
      () =>
        new Promise((resolve) => {
          releaseRefresh = () =>
            resolve({
              accessToken: "new-access-token",
              refreshToken: "new-refresh-token",
              idToken: "new-id-token",
              expiresAt: Math.floor(Date.now() / 1000) + 600,
            });
        }),
    );
    const interceptor = createAuthInterceptor({
      getAccessToken: getAccessTokenMock,
      getRefreshToken: getRefreshTokenMock,
      getExpiresAt: getExpiresAtMock,
      refreshTokens: refreshTokensMock,
    });
    const next = vi.fn(async (req: { header: Headers }) => ({ header: req.header, message: "ok" }));

    // Act
    const reqA = fakeRequest();
    const reqB = fakeRequest();
    const callA = interceptor(next as never)(reqA as never);
    const callB = interceptor(next as never)(reqB as never);
    await Promise.resolve();
    await Promise.resolve();
    releaseRefresh();
    await Promise.all([callA, callB]);

    // Assert
    expect(refreshTokensMock).toHaveBeenCalledOnce();
    expect(reqA.header.get("Authorization")).toBe("Bearer new-access-token");
    expect(reqB.header.get("Authorization")).toBe("Bearer new-access-token");
  });
});
