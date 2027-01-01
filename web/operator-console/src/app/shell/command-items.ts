import type { NavItem } from "@minerva/shell";
import type { CommandItem } from "@minerva/ui";

/** A searchable resource and the page it opens. */
export interface CommandResource {
  id: string;
  label: string;
  keywords?: readonly string[];
  to: string;
}

interface CommandItemsInput {
  pages: readonly NavItem[];
  pageLabel: (item: NavItem) => string;
  resources: readonly CommandResource[];
  labels: {
    pages: string;
    resources: string;
  };
  go: (to: string) => void;
}

/**
 * Items for the ⌘K palette: every page of the navigation, then the resources
 * that have a detail route to land on. The Operator routes are flat, so unlike
 * the Tenant Console there are no scopes to switch.
 */
export function buildCommandItems({ pages, pageLabel, resources, labels, go }: CommandItemsInput): CommandItem[] {
  const pageItems = pages.map<CommandItem>((page) => ({
    id: `page:${page.id}`,
    label: pageLabel(page),
    group: labels.pages,
    onSelect: () => go(page.to),
  }));

  const resourceItems = resources.map<CommandItem>((resource) => ({
    id: resource.id,
    label: resource.label,
    group: labels.resources,
    keywords: resource.keywords ? [...resource.keywords] : undefined,
    onSelect: () => go(resource.to),
  }));

  return [...pageItems, ...resourceItems];
}
