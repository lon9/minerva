import { describe, expect, it } from "vitest";
import { generateCodeChallenge, generateCodeVerifier, generateNonce, generateState } from "./pkce";

describe("PKCE utilities", () => {
  describe("generateCodeVerifier", () => {
    it("returns a string of length between 43 and 128 characters", () => {
      const verifier = generateCodeVerifier();
      expect(verifier).toBeTypeOf("string");
      expect(verifier.length).toBeGreaterThanOrEqual(43);
      expect(verifier.length).toBeLessThanOrEqual(128);
    });

    it("returns URL-safe characters only (alphanumeric, -, ., _, ~)", () => {
      const verifier = generateCodeVerifier();
      const urlSafeRegex = /^[A-Za-z0-9\-._~]+$/;
      expect(verifier).toMatch(urlSafeRegex);
    });

    it("returns different values on repeated calls (cryptographically random)", () => {
      const verifier1 = generateCodeVerifier();
      const verifier2 = generateCodeVerifier();
      expect(verifier1).not.toBe(verifier2);
    });
  });

  describe("generateCodeChallenge", () => {
    it("returns a code challenge from a code verifier", async () => {
      const verifier = generateCodeVerifier();
      const challenge = await generateCodeChallenge(verifier);
      expect(challenge).toBeTypeOf("string");
      expect(challenge.length).toBeGreaterThan(0);
    });

    it("returns URL-safe base64url encoded string (no padding)", async () => {
      const verifier = generateCodeVerifier();
      const challenge = await generateCodeChallenge(verifier);
      const base64UrlRegex = /^[A-Za-z0-9\-_]+$/;
      expect(challenge).toMatch(base64UrlRegex);
    });

    it("returns the same challenge for the same verifier", async () => {
      const verifier = generateCodeVerifier();
      const challenge1 = await generateCodeChallenge(verifier);
      const challenge2 = await generateCodeChallenge(verifier);
      expect(challenge1).toBe(challenge2);
    });
  });

  describe("generateState", () => {
    it("returns a random state string for CSRF protection", () => {
      const state = generateState();
      expect(state).toBeTypeOf("string");
      expect(state.length).toBeGreaterThan(0);
    });

    it("returns URL-safe characters only", () => {
      const state = generateState();
      const urlSafeRegex = /^[A-Za-z0-9\-._~]+$/;
      expect(state).toMatch(urlSafeRegex);
    });

    it("returns different values on repeated calls", () => {
      const state1 = generateState();
      const state2 = generateState();
      expect(state1).not.toBe(state2);
    });
  });

  describe("generateNonce", () => {
    it("returns a random nonce string for IDToken replay protection", () => {
      const nonce = generateNonce();
      expect(nonce).toBeTypeOf("string");
      expect(nonce.length).toBeGreaterThan(0);
    });

    it("returns URL-safe characters only", () => {
      const nonce = generateNonce();
      const urlSafeRegex = /^[A-Za-z0-9\-._~]+$/;
      expect(nonce).toMatch(urlSafeRegex);
    });

    it("returns different values on repeated calls", () => {
      const nonce1 = generateNonce();
      const nonce2 = generateNonce();
      expect(nonce1).not.toBe(nonce2);
    });
  });
});
