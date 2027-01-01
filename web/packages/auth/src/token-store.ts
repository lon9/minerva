/**
 * Token storage contract. Implementations must NOT persist tokens
 * to localStorage/sessionStorage per ADR-0015.
 */
export interface TokenStore {
  setTokens(tokens: AuthTokens): void;
  getTokens(): AuthTokens | null;
  getAccessToken(): string | null;
  getRefreshToken(): string | null;
  getIdToken(): string | null;
  getExpiresAt(): number | null;
  clear(): void;
}

export interface AuthTokens {
  accessToken: string;
  refreshToken: string;
  idToken: string;
  expiresAt: number; // Unix timestamp in seconds
}

/**
 * Memory-only token storage per ADR-0015.
 * Tokens are never persisted to localStorage/sessionStorage.
 * Page reload clears all tokens, triggering re-authentication.
 */
export class InMemoryTokenStore implements TokenStore {
  private tokens: AuthTokens | null = null;

  setTokens(tokens: AuthTokens): void {
    this.tokens = { ...tokens };
  }

  getTokens(): AuthTokens | null {
    return this.tokens ? { ...this.tokens } : null;
  }

  getAccessToken(): string | null {
    return this.tokens?.accessToken ?? null;
  }

  getRefreshToken(): string | null {
    return this.tokens?.refreshToken ?? null;
  }

  getIdToken(): string | null {
    return this.tokens?.idToken ?? null;
  }

  getExpiresAt(): number | null {
    return this.tokens?.expiresAt ?? null;
  }

  clear(): void {
    this.tokens = null;
  }
}
