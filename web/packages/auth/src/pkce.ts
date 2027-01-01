// PKCE (RFC 7636) utilities for OAuth2 Authorization Code flow
// All random values use Web Crypto API for cryptographically secure randomness

const UNRESERVED_CHARS = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-._~";

/**
 * Generates a cryptographically random code_verifier for PKCE.
 * Length is randomly selected between 43 and 128 characters per RFC 7636.
 */
export function generateCodeVerifier(): string {
  const length = Math.floor(Math.random() * 86) + 43; // 43-128
  const array = new Uint8Array(length);
  crypto.getRandomValues(array);

  let result = "";
  for (let i = 0; i < length; i++) {
    result += UNRESERVED_CHARS[array[i] % UNRESERVED_CHARS.length];
  }
  return result;
}

/**
 * Generates the code_challenge from a code_verifier using SHA-256 + base64url encoding.
 * (S256 method per RFC 7636)
 */
export async function generateCodeChallenge(verifier: string): Promise<string> {
  const encoder = new TextEncoder();
  const data = encoder.encode(verifier);
  const hash = await crypto.subtle.digest("SHA-256", data);
  return base64UrlEncode(new Uint8Array(hash));
}

/**
 * Generates a state value for CSRF protection / request binding.
 */
export function generateState(): string {
  const bytes = new Uint8Array(32);
  crypto.getRandomValues(bytes);
  return base64UrlEncode(bytes);
}

/**
 * Generates a nonce for IDToken replay protection / request binding.
 */
export function generateNonce(): string {
  const bytes = new Uint8Array(32);
  crypto.getRandomValues(bytes);
  return base64UrlEncode(bytes);
}

/**
 * Encodes bytes to URL-safe base64 (base64url) without padding.
 * Used for PKCE and random state/nonce values.
 */
function base64UrlEncode(bytes: Uint8Array): string {
  // Convert to base64
  const binaryString = String.fromCharCode.apply(null, Array.from(bytes));
  const base64 = btoa(binaryString);

  // Convert to base64url (replace standard base64 chars with URL-safe equivalents)
  // and remove padding
  return base64.replace(/\+/g, "-").replace(/\//g, "_").replace(/=+$/, "");
}
