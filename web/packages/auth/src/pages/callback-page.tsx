import { getErrorMessage } from "@minerva/api-client";
import { useTranslation } from "@minerva/i18n";
import { useEffect, useRef, useState } from "react";
import { useNavigate } from "react-router-dom";
import { handleCallback } from "../callback";
import { tokenStore, useAuth } from "../context";
import type { AuthPageOptions } from "./types";

/**
 * Builds the page rendered at /auth/callback. It exchanges the authorization
 * code for tokens and validates the ID token (design doc 5章 step 4), then
 * navigates client-side to the validated original path. Deliberately does NOT
 * do a full-page navigation here: the tokens handleCallback just wrote are
 * in-memory only (ADR-0015), and a page reload would discard them.
 */
export function createCallbackPage({ getAuthConfig }: AuthPageOptions): () => React.ReactElement {
  // biome-ignore lint/correctness/noComponentHookFactories: page factory binds per-app auth config once at startup
  return function CallbackPage(): React.ReactElement {
    const navigate = useNavigate();
    const auth = useAuth();
    const { t } = useTranslation();
    const [error, setError] = useState<string | null>(null);
    // The effect lists its dependencies honestly; this ref is what makes it one-shot: the authorization code in the URL is single-use, so the effect must not act twice.
    const started = useRef(false);

    useEffect(() => {
      if (started.current) return;
      started.current = true;

      const config = getAuthConfig();
      handleCallback({
        hydraPublicUrl: config.hydraPublicUrl,
        hydraIssuer: config.hydraIssuer,
        clientId: config.clientId,
        redirectUri: config.redirectUri,
        tokenStore,
      })
        .then((result) => {
          auth.setCurrentUser(result.currentUser);
          navigate(result.redirectPath, { replace: true });
        })
        .catch((err: unknown) => {
          setError(getErrorMessage(err, t("auth.callbackFailed")));
        });
    }, [auth.setCurrentUser, navigate, t]);

    if (error) {
      return <div role="alert">{error}</div>;
    }

    return <div>{t("auth.completingLogin")}</div>;
  };
}
