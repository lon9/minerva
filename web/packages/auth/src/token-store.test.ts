import { beforeEach, describe, expect, it } from "vitest";
import { InMemoryTokenStore } from "./token-store";

describe("InMemoryTokenStore", () => {
  let store: InMemoryTokenStore;

  beforeEach(() => {
    store = new InMemoryTokenStore();
  });

  describe("setTokens", () => {
    it("stores tokens in memory", () => {
      const tokens = {
        accessToken: "access-token-123",
        refreshToken: "refresh-token-456",
        idToken: "id-token-789",
        expiresAt: Math.floor(Date.now() / 1000) + 600,
      };

      store.setTokens(tokens);
      const retrieved = store.getTokens();

      expect(retrieved).not.toBeNull();
      expect(retrieved?.accessToken).toBe(tokens.accessToken);
    });
  });

  describe("getTokens", () => {
    it("returns null when no tokens are set", () => {
      expect(store.getTokens()).toBeNull();
    });

    it("returns stored tokens", () => {
      const tokens = {
        accessToken: "test-access",
        refreshToken: "test-refresh",
        idToken: "test-id",
        expiresAt: 9999999999,
      };

      store.setTokens(tokens);
      expect(store.getTokens()).toEqual(tokens);
    });

    it("returns tokens until they are cleared", () => {
      const tokens = {
        accessToken: "test",
        refreshToken: "test",
        idToken: "test",
        expiresAt: 9999999999,
      };

      store.setTokens(tokens);
      expect(store.getTokens()).not.toBeNull();

      store.clear();
      expect(store.getTokens()).toBeNull();
    });
  });

  describe("clear", () => {
    it("clears all tokens from memory", () => {
      const tokens = {
        accessToken: "test",
        refreshToken: "test",
        idToken: "test",
        expiresAt: 9999999999,
      };

      store.setTokens(tokens);
      expect(store.getTokens()).not.toBeNull();

      store.clear();
      expect(store.getTokens()).toBeNull();
    });
  });

  describe("getAccessToken", () => {
    it("returns null when no tokens are stored", () => {
      expect(store.getAccessToken()).toBeNull();
    });

    it("returns the access token when stored", () => {
      const tokens = {
        accessToken: "my-access-token",
        refreshToken: "my-refresh",
        idToken: "my-id",
        expiresAt: 9999999999,
      };

      store.setTokens(tokens);
      expect(store.getAccessToken()).toBe("my-access-token");
    });
  });

  describe("getRefreshToken", () => {
    it("returns null when no tokens are stored", () => {
      expect(store.getRefreshToken()).toBeNull();
    });

    it("returns the refresh token when stored", () => {
      const tokens = {
        accessToken: "my-access",
        refreshToken: "my-refresh-token",
        idToken: "my-id",
        expiresAt: 9999999999,
      };

      store.setTokens(tokens);
      expect(store.getRefreshToken()).toBe("my-refresh-token");
    });
  });

  describe("getIdToken", () => {
    it("returns null when no tokens are stored", () => {
      expect(store.getIdToken()).toBeNull();
    });

    it("returns the ID token when stored", () => {
      const tokens = {
        accessToken: "my-access",
        refreshToken: "my-refresh",
        idToken: "my-id-token",
        expiresAt: 9999999999,
      };

      store.setTokens(tokens);
      expect(store.getIdToken()).toBe("my-id-token");
    });
  });

  describe("getExpiresAt", () => {
    it("returns null when no tokens are stored", () => {
      expect(store.getExpiresAt()).toBeNull();
    });

    it("returns the expiration timestamp when stored", () => {
      const expiresAt = 9999999999;
      const tokens = {
        accessToken: "access",
        refreshToken: "refresh",
        idToken: "id",
        expiresAt,
      };

      store.setTokens(tokens);
      expect(store.getExpiresAt()).toBe(expiresAt);
    });
  });

  describe("memory-only guarantee", () => {
    it("never persists tokens to localStorage", () => {
      const tokens = {
        accessToken: "secret-access",
        refreshToken: "secret-refresh",
        idToken: "secret-id",
        expiresAt: 9999999999,
      };

      store.setTokens(tokens);

      // Verify localStorage is empty (per ADR-0015)
      expect(localStorage.getItem("auth-tokens")).toBeNull();
      expect(localStorage.length).toBe(0);
    });

    it("never persists tokens to sessionStorage", () => {
      const tokens = {
        accessToken: "secret-access",
        refreshToken: "secret-refresh",
        idToken: "secret-id",
        expiresAt: 9999999999,
      };

      store.setTokens(tokens);

      // Verify sessionStorage is empty (per ADR-0015)
      // Note: sessionStorage is used only for transient auth flow values
      // (code_verifier, state, nonce, original path) which are deleted after use
      expect(sessionStorage.getItem("auth-tokens")).toBeNull();
    });
  });
});
