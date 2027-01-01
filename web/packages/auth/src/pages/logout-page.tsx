import { useTranslation } from "@minerva/i18n";
import { useQueryClient } from "@tanstack/react-query";
import { useEffect, useRef } from "react";
import { tokenStore, useAuth } from "../context";
import { handleLogout } from "../logout";
import type { AuthPageOptions } from "./types";

/**
 * Builds the page rendered at /logout. Per design doc 5.1: clearing local
 * state alone is not a real logout (Hydra's login session would silently
 * re-authenticate on the next /oauth2/auth visit), so this also revokes the
 * refresh token and ends with a full-page navigation to Hydra's
 * RP-Initiated Logout.
 */
export function createLogoutPage({ getAuthConfig }: AuthPageOptions): () => React.ReactElement {
  // biome-ignore lint/correctness/noComponentHookFactories: page factory binds per-app auth config once at startup
  return function LogoutPage(): React.ReactElement {
    const auth = useAuth();
    const queryClient = useQueryClient();
    const { t } = useTranslation();
    // The effect lists its dependencies honestly; this ref is what makes it one-shot: logout must run exactly once per mount.
    const started = useRef(false);

    useEffect(() => {
      if (started.current) return;
      started.current = true;

      // handleLogout must run first: its own first synchronous steps read
      // tokenStore's idToken/refreshToken (needed for Hydra's revoke and
      // RP-Initiated Logout calls) before clearing the store itself.
      // clearAuth() also clears tokenStore (context.tsx) - calling it first,
      // as this used to, would wipe those tokens before handleLogout ever
      // saw them, silently dropping id_token_hint from the logout URL (a
      // real Hydra container rejects that outright once
      // post_logout_redirect_uri is set - confirmed via
      // web/e2e/tests/console-flow.spec.ts). Calling clearAuth() right after
      // is still safe and immediate: handleLogout's tokenStore reads/clear
      // above happen synchronously before its first await.
      const config = getAuthConfig();
      void handleLogout({
        hydraPublicUrl: config.hydraPublicUrl,
        postLogoutRedirectUri: `${window.location.origin}/login`,
        tokenStore,
        queryClient,
      });
      auth.clearAuth();
    }, [auth.clearAuth, queryClient]);

    return <div>{t("auth.loggingOut")}</div>;
  };
}
