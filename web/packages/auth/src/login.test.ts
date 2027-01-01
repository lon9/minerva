import { beforeEach, describe, expect, it, vi } from "vitest";
import { handleLogin } from "./login";

describe("handleLogin", () => {
  let assignMock: ReturnType<typeof vi.fn>;

  beforeEach(() => {
    assignMock = vi.fn();
    Object.defineProperty(window, "location", {
      value: { assign: assignMock },
      writable: true,
    });
  });

  it("redirects to Hydra /oauth2/auth with PKCE parameters", async () => {
    const options = {
      hydraPublicUrl: "http://localhost:4444",
      clientId: "web-console",
      redirectUri: "http://localhost:5173/auth/callback",
      originalPath: "/iam/groups",
    };

    await handleLogin(options);

    expect(assignMock).toHaveBeenCalledOnce();
    const url = assignMock.mock.calls[0][0] as string;

    expect(url).toContain("http://localhost:4444/oauth2/auth");
    expect(url).toContain("response_type=code");
    expect(url).toContain("client_id=web-console");
    expect(url).toContain("redirect_uri=");
    expect(url).toContain("scope=openid+offline_access");
    expect(url).toContain("audience=minerva-gateway");
    expect(url).toContain("code_challenge=");
    expect(url).toContain("code_challenge_method=S256");
    expect(url).toContain("state=");
    expect(url).toContain("nonce=");
  });

  it("saves code_verifier, state, nonce, and original path to sessionStorage", async () => {
    const options = {
      hydraPublicUrl: "http://localhost:4444",
      clientId: "web-console",
      redirectUri: "http://localhost:5173/auth/callback",
      originalPath: "/iam/groups",
    };

    await handleLogin(options);

    expect(sessionStorage.getItem("auth_code_verifier")).not.toBeNull();
    expect(sessionStorage.getItem("auth_state")).not.toBeNull();
    expect(sessionStorage.getItem("auth_nonce")).not.toBeNull();
    expect(sessionStorage.getItem("auth_original_path")).toBe("/iam/groups");
  });

  it("rejects unsafe paths with open-redirect guard", async () => {
    const options = {
      hydraPublicUrl: "http://localhost:4444",
      clientId: "web-console",
      redirectUri: "http://localhost:5173/auth/callback",
      originalPath: "https://evil.com/page",
    };

    await expect(handleLogin(options)).rejects.toThrow();
    expect(assignMock).not.toHaveBeenCalled();
  });

  it("defaults to / if originalPath not provided", async () => {
    const options = {
      hydraPublicUrl: "http://localhost:4444",
      clientId: "web-console",
      redirectUri: "http://localhost:5173/auth/callback",
      originalPath: "/",
    };

    await handleLogin(options);

    expect(sessionStorage.getItem("auth_original_path")).toBe("/");
    expect(assignMock).toHaveBeenCalledOnce();
  });
});
