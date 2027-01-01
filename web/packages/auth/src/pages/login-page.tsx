import { useTranslation } from "@minerva/i18n";
import { useEffect, useRef, useState } from "react";
import { useLocation } from "react-router-dom";
import { handleLogin } from "../login";
import type { AuthPageOptions } from "./types";

interface LoginLocationState {
  from?: string;
}

/**
 * Builds the page rendered at /login. It immediately kicks off the
 * Authorization Code + PKCE redirect to Hydra (design doc 5章 step 1).
 * originalPath comes from RequireAuth's redirect state, falling back to "/"
 * for a direct visit.
 */
export function createLoginPage({ getAuthConfig }: AuthPageOptions): () => React.ReactElement {
  // biome-ignore lint/correctness/noComponentHookFactories: page factory binds per-app auth config once at startup
  return function LoginPage(): React.ReactElement {
    const location = useLocation();
    const { t } = useTranslation();
    const [error, setError] = useState<string | null>(null);
    // The effect lists its dependencies honestly; this ref is what makes it one-shot: this page only fires the one-time redirect to Hydra, it must not react to later location changes.
    const started = useRef(false);

    useEffect(() => {
      if (started.current) return;
      started.current = true;

      const state = location.state as LoginLocationState | null;
      const originalPath = state?.from ?? "/";
      const config = getAuthConfig();

      handleLogin({
        hydraPublicUrl: config.hydraPublicUrl,
        clientId: config.clientId,
        redirectUri: config.redirectUri,
        originalPath,
      }).catch((err: unknown) => {
        setError(err instanceof Error ? err.message : t("auth.loginFailed"));
      });
    }, [location.state, t]);

    if (error) {
      return <div role="alert">{error}</div>;
    }

    return <div>{t("auth.redirectingToLogin")}</div>;
  };
}
