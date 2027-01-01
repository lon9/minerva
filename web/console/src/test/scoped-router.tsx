import React from "react";
import { MemoryRouter, Route, Routes } from "react-router-dom";

export const SCOPE_PARAMS = { org: "acme-o1", project: "web-p1", env: "prod-e1" } as const;

const ROUTES = {
  organization: { pattern: "/o/:org/*", entry: `/o/${SCOPE_PARAMS.org}/page` },
  project: { pattern: "/o/:org/p/:project/*", entry: `/o/${SCOPE_PARAMS.org}/p/${SCOPE_PARAMS.project}/page` },
  environment: {
    pattern: "/o/:org/p/:project/e/:env/*",
    entry: `/o/${SCOPE_PARAMS.org}/p/${SCOPE_PARAMS.project}/e/${SCOPE_PARAMS.env}/page`,
  },
} as const;

/**
 * Renders children at a scoped URL, so components that build links from the
 * route params (useScopePaths) see the same params they get in the app.
 */
export function ScopedRouter({
  scope,
  children,
}: {
  scope: keyof typeof ROUTES;
  children: React.ReactNode;
}): React.ReactElement {
  const { pattern, entry } = ROUTES[scope];
  return (
    <MemoryRouter initialEntries={[entry]}>
      <Routes>
        <Route path={pattern} element={children} />
      </Routes>
    </MemoryRouter>
  );
}
