import React from "react";
import { Navigate } from "react-router-dom";
import { readLastScope } from "../lib/routing/last-scope";

/**
 * `/` has no content of its own (ADR-0124): it forwards to the Project (or
 * Organization) the user was last in, or to the Organization picker.
 */
export function HomeRedirect(): React.ReactElement {
  const last = readLastScope();
  const to = !last ? "/o" : last.project ? `/o/${last.org}/p/${last.project}` : `/o/${last.org}`;
  return <Navigate to={to} replace />;
}
