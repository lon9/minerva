import React, { createContext, useContext } from "react";

/** Renews the access token now, whatever its remaining lifetime. */
export type RefreshSession = () => Promise<unknown>;

// Outside the signed-in shell (tests) there is no session to renew.
const SessionRefreshContext = createContext<RefreshSession>(async () => undefined);

export function SessionRefreshProvider({
  refresh,
  children,
}: {
  refresh: RefreshSession;
  children: React.ReactNode;
}): React.ReactElement {
  return <SessionRefreshContext.Provider value={refresh}>{children}</SessionRefreshContext.Provider>;
}

export function useRefreshSession(): RefreshSession {
  return useContext(SessionRefreshContext);
}
