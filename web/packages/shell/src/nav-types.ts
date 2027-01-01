export interface NavItem {
  id: string;
  labelKey: string;
  to: string;
  /** NavLink `end`: the item must not stay highlighted for its sub-routes. */
  end?: boolean;
  /** The page shows one Environment's resources (marked in the nav, ADR-0124). */
  environmentScoped?: boolean;
}

export interface NavGroup {
  id: string;
  labelKey: string;
  items: NavItem[];
}

export function flattenNavigation(groups: readonly NavGroup[]): NavItem[] {
  return groups.flatMap((group) => group.items);
}
