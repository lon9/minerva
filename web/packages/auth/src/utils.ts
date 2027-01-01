/**
 * Validates that a path is same-origin and relative, preventing open-redirect attacks.
 * Used in /login (capturing original path) and /auth/callback (redirecting after auth).
 * Per design doc 5 step 0 and 5 step 4: "復帰時に自アプリ内の相対パスであることを検証"
 */
export function validateSameOriginPath(path: string): string {
  if (!path || typeof path !== "string") {
    throw new Error("Path must be a non-empty string");
  }

  // Reject empty path
  if (path.length === 0) {
    throw new Error("Path cannot be empty");
  }

  // Reject paths that don't start with /
  // (relative paths without leading / could be interpreted as relative URLs by browsers)
  if (!path.startsWith("/")) {
    throw new Error("Path must start with /");
  }

  // Reject protocol-relative URLs (//example.com/page)
  if (path.startsWith("//")) {
    throw new Error("Protocol-relative URLs are not allowed");
  }

  // Reject common XSS schemes
  const urlSchemes = ["javascript:", "data:", "vbscript:", "file:"];
  const lowerPath = path.toLowerCase();
  for (const scheme of urlSchemes) {
    if (lowerPath.includes(scheme)) {
      throw new Error(`URL scheme "${scheme}" is not allowed`);
    }
  }

  // At this point, path is guaranteed to be:
  // - starts with /
  // - is not protocol-relative
  // - does not contain XSS schemes
  // It's a safe same-origin relative path
  return path;
}

/**
 * Saves transient auth flow values to sessionStorage.
 * These are deleted after use and differ from tokens (which are never persisted).
 */
export function saveAuthFlowState(codeVerifier: string, state: string, nonce: string, originalPath: string): void {
  sessionStorage.setItem("auth_code_verifier", codeVerifier);
  sessionStorage.setItem("auth_state", state);
  sessionStorage.setItem("auth_nonce", nonce);
  sessionStorage.setItem("auth_original_path", originalPath);
}

/**
 * Reads and clears transient auth flow values from sessionStorage.
 * Returns null if any value is missing (state validation failure).
 */
export function readAndClearAuthFlowState(): {
  codeVerifier: string;
  state: string;
  nonce: string;
  originalPath: string;
} | null {
  const codeVerifier = sessionStorage.getItem("auth_code_verifier");
  const state = sessionStorage.getItem("auth_state");
  const nonce = sessionStorage.getItem("auth_nonce");
  const originalPath = sessionStorage.getItem("auth_original_path");

  // All four must be present
  if (!codeVerifier || !state || !nonce || !originalPath) {
    return null;
  }

  // Clear immediately after reading
  sessionStorage.removeItem("auth_code_verifier");
  sessionStorage.removeItem("auth_state");
  sessionStorage.removeItem("auth_nonce");
  sessionStorage.removeItem("auth_original_path");

  return { codeVerifier, state, nonce, originalPath };
}
