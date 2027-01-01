import React, { createContext, useContext } from "react";

interface CurrentProjectContextValue {
  /** Empty on routes outside `/p/:project`. */
  projectId: string;
  /** Empty on routes outside `/e/:env`: the Environment is unselected there. */
  environmentId: string;
}

const CurrentProjectContext = createContext<CurrentProjectContextValue | null>(null);

/**
 * Makes the Project and Environment named by the URL (`/p/:project/e/:env`,
 * resolved by ProjectScope/EnvironmentScope) available to every page below
 * them. Switching either is navigation, so there are no setters (ADR-0124).
 */
export function CurrentProjectProvider({
  projectId,
  environmentId = "",
  children,
}: {
  projectId: string;
  environmentId?: string;
  children: React.ReactNode;
}): React.ReactElement {
  return (
    <CurrentProjectContext.Provider value={{ projectId, environmentId }}>{children}</CurrentProjectContext.Provider>
  );
}

export function useCurrentProject(): CurrentProjectContextValue {
  const context = useContext(CurrentProjectContext);
  if (!context) {
    throw new Error("useCurrentProject must be used within a CurrentProjectProvider");
  }
  return context;
}
