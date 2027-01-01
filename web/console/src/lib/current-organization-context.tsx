import React, { createContext, useContext } from "react";

interface CurrentOrganizationContextValue {
  organizationId: string;
}

const CurrentOrganizationContext = createContext<CurrentOrganizationContextValue | null>(null);

/**
 * Makes the Organization named by the URL (`/o/:org`, resolved by
 * OrganizationScope) available to every page below it. Switching Organization
 * is navigation, so there is no setter (ADR-0124). Organization is the
 * higher-level scope (ADR-0058), so this wraps CurrentProjectProvider.
 */
export function CurrentOrganizationProvider({
  organizationId,
  children,
}: {
  organizationId: string;
  children: React.ReactNode;
}): React.ReactElement {
  return (
    <CurrentOrganizationContext.Provider value={{ organizationId }}>{children}</CurrentOrganizationContext.Provider>
  );
}

export function useCurrentOrganization(): CurrentOrganizationContextValue {
  const context = useContext(CurrentOrganizationContext);
  if (!context) {
    throw new Error("useCurrentOrganization must be used within a CurrentOrganizationProvider");
  }
  return context;
}
