import { cn } from "@minerva/ui";
import React from "react";
import { NavLink } from "react-router-dom";

export interface RouteTab {
  /** Relative to the route that renders the tabs ("." is the index tab), or an absolute path. */
  to: string;
  label: string;
}

/**
 * Detail-page tabs that are routes, not component state (ADR-0124): each tab
 * has its own URL, so a link opens the same tab and back/forward walk through
 * them. Links rather than a Radix `tablist`, since the panel is a route.
 */
export function RouteTabs({ tabs, label }: { tabs: readonly RouteTab[]; label: string }): React.ReactElement {
  return (
    <nav aria-label={label} className="flex items-center gap-1 overflow-x-auto border-b border-border pb-px">
      {tabs.map((tab) => (
        <NavLink
          key={tab.to}
          to={tab.to}
          end
          className={({ isActive }) =>
            cn(
              "-mb-px inline-flex items-center whitespace-nowrap border-b-2 px-3 py-2 text-sm font-medium transition-colors",
              "hover:text-foreground focus-visible:outline-2 focus-visible:outline-ring",
              isActive ? "border-primary text-foreground" : "border-transparent text-muted-foreground",
            )
          }
        >
          {tab.label}
        </NavLink>
      ))}
    </nav>
  );
}
