import { useTranslation } from "@minerva/i18n";
import { cn } from "@minerva/ui";
import React, { useEffect } from "react";
import { NavLink, useLocation } from "react-router-dom";
import type { NavGroup } from "./nav-types";
import { useCollapsedGroups } from "./use-collapsed-groups";

interface SideNavProps {
  groups: readonly NavGroup[];
  /** Called after a link is followed, so a drawer can close itself. */
  onNavigate?: () => void;
}

function Chevron({ open }: { open: boolean }): React.ReactElement {
  return (
    <svg
      aria-hidden="true"
      width="12"
      height="12"
      viewBox="0 0 12 12"
      fill="none"
      stroke="currentColor"
      strokeWidth="1.5"
      className={cn("transition-transform", open ? "rotate-90" : "")}
    >
      <path d="M4 2l4 4-4 4" />
    </svg>
  );
}

/** The scope-aware left navigation, grouped and collapsible (ADR-0124). */
export function SideNav({ groups, onNavigate }: SideNavProps): React.ReactElement {
  const { t } = useTranslation();
  const { pathname } = useLocation();
  const { collapsed, toggle, expand } = useCollapsedGroups();

  // Arriving at a page reveals its group, but the viewer can still collapse it afterwards. `groups` must be a
  // stable reference (memoised or constant) or every render would re-open the groups the viewer collapsed.
  useEffect(() => {
    const currentGroupIds = groups
      .filter((group) => group.items.some((item) => pathname === item.to || pathname.startsWith(`${item.to}/`)))
      .map((group) => group.id);
    if (currentGroupIds.length > 0) expand(currentGroupIds);
  }, [groups, pathname, expand]);

  return (
    <nav aria-label={t("shell.mainNavigation")} className="space-y-4 p-3 text-sm">
      {groups.map((group) => {
        const open = !collapsed.includes(group.id);
        const listId = `nav-group-${group.id}`;
        return (
          <section key={group.id}>
            <button
              type="button"
              aria-expanded={open}
              aria-controls={listId}
              onClick={() => toggle(group.id)}
              className="mb-1 flex w-full items-center gap-1.5 rounded px-2 py-1 text-xs font-semibold uppercase tracking-wide text-muted-foreground hover:text-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
            >
              <Chevron open={open} />
              {t(group.labelKey)}
            </button>
            {open && (
              <ul id={listId} className="space-y-0.5">
                {group.items.map((item) => (
                  <li key={item.id}>
                    <NavLink
                      to={item.to}
                      end={item.end}
                      onClick={onNavigate}
                      className={({ isActive }) =>
                        cn(
                          "block rounded px-2 py-1.5 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring",
                          isActive
                            ? "bg-accent font-medium text-accent-foreground"
                            : "text-muted-foreground hover:bg-accent hover:text-accent-foreground",
                        )
                      }
                    >
                      {t(item.labelKey)}
                      {item.environmentScoped && (
                        <span
                          className="ml-1.5 rounded border border-border px-1 text-[10px] uppercase leading-4 tracking-wide text-muted-foreground"
                          title={t("shell.environmentScoped")}
                        >
                          <span aria-hidden="true">env</span>
                          <span className="sr-only">{t("shell.environmentScoped")}</span>
                        </span>
                      )}
                    </NavLink>
                  </li>
                ))}
              </ul>
            )}
          </section>
        );
      })}
    </nav>
  );
}
