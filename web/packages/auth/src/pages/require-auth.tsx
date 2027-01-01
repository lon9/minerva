import type { ReactElement } from "react";
import { Navigate, useLocation } from "react-router-dom";
import { useAuth } from "../context";

interface RequireAuthProps {
  children: ReactElement;
}

/**
 * Route guard: redirects to /login (preserving the current path + query in
 * router state) when there is no authenticated user. Per design doc 5章
 * step 0 and 6章's known tradeoff, isAuthenticated is always false right
 * after a page reload (tokens are memory-only), so this redirect fires on
 * every fresh load until re-authenticated.
 */
export function RequireAuth({ children }: RequireAuthProps): ReactElement {
  const auth = useAuth();
  const location = useLocation();

  if (!auth.isAuthenticated) {
    const from = `${location.pathname}${location.search}`;
    return <Navigate to="/login" state={{ from }} replace />;
  }

  return children;
}
