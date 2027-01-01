import React, { createContext, ReactNode, useCallback, useContext, useState } from "react";
import { type AuthTokens, InMemoryTokenStore } from "./token-store";
import type { CurrentUser } from "./types";

export type { CurrentUser } from "./types";

export interface AuthContextType {
  currentUser: CurrentUser | null;
  isAuthenticated: boolean;
  setCurrentUser: (user: CurrentUser | null) => void;
  getAccessToken: () => string | null;
  getRefreshToken: () => string | null;
  getIdToken: () => string | null;
  getExpiresAt: () => number | null;
  setTokens: (tokens: AuthTokens) => void;
  clearAuth: () => void;
}

const AuthContext = createContext<AuthContextType | undefined>(undefined);

export function createAuthContext(): React.Context<AuthContextType | undefined> {
  return AuthContext;
}

interface AuthProviderProps {
  children: ReactNode;
}

// Shared singleton so page-level handlers (handleCallback, handleLogout) that
// need the full TokenStore contract write into the same store this context
// reads from via getAccessToken/getRefreshToken/getIdToken below.
export const tokenStore = new InMemoryTokenStore();

/**
 * AuthProvider manages authentication state, including in-memory token storage.
 * Tokens are NEVER persisted to localStorage/sessionStorage per ADR-0015.
 */
export function AuthProvider({ children }: AuthProviderProps): ReactNode {
  const [currentUser, setCurrentUser] = useState<CurrentUser | null>(null);

  const getAccessToken = useCallback(() => tokenStore.getAccessToken(), []);
  const getRefreshToken = useCallback(() => tokenStore.getRefreshToken(), []);
  const getIdToken = useCallback(() => tokenStore.getIdToken(), []);
  const getExpiresAt = useCallback(() => tokenStore.getExpiresAt(), []);

  const setTokens = useCallback((tokens: AuthTokens) => {
    tokenStore.setTokens(tokens);
  }, []);

  const clearAuth = useCallback(() => {
    tokenStore.clear();
    setCurrentUser(null);
  }, []);

  const value: AuthContextType = {
    currentUser,
    isAuthenticated: currentUser !== null,
    setCurrentUser,
    getAccessToken,
    getRefreshToken,
    getIdToken,
    getExpiresAt,
    setTokens,
    clearAuth,
  };

  return <AuthContext.Provider value={value}>{children}</AuthContext.Provider>;
}

export function useAuth(): AuthContextType {
  const context = useContext(AuthContext);
  if (!context) {
    throw new Error("useAuth must be used within an AuthProvider");
  }
  return context;
}
