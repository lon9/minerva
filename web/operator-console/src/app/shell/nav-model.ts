import type { NavGroup } from "@minerva/shell";

/** The Operator Console's left navigation. Unlike the Tenant Console it has no Org/Project/Environment scope, so the tree is fixed. */
export const OPERATOR_NAVIGATION: readonly NavGroup[] = [
  {
    id: "overview",
    labelKey: "operatorNav.group.overview",
    items: [{ id: "dashboard", labelKey: "operatorNav.dashboard", to: "/", end: true }],
  },
  {
    id: "access",
    labelKey: "operatorNav.group.access",
    items: [
      { id: "accessRequests", labelKey: "operatorNav.accessRequests", to: "/access-requests" },
      { id: "operators", labelKey: "operatorNav.operators", to: "/operators" },
      { id: "trustedSystemServices", labelKey: "operatorNav.trustedSystemServices", to: "/trusted-system-services" },
      { id: "identityProviders", labelKey: "operatorNav.identityProviders", to: "/identity-providers" },
    ],
  },
  {
    id: "platform",
    labelKey: "operatorNav.group.platform",
    items: [
      { id: "serviceGraph", labelKey: "operatorNav.serviceGraph", to: "/services/graph" },
      { id: "clusters", labelKey: "operatorNav.clusters", to: "/clusters" },
      { id: "projectDeletions", labelKey: "operatorNav.projectDeletions", to: "/project-deletions" },
      { id: "orphanedResources", labelKey: "operatorNav.orphanedResources", to: "/orphaned-resources" },
      { id: "customDomains", labelKey: "operatorNav.customDomains", to: "/custom-domains" },
      { id: "manifestTemplates", labelKey: "operatorNav.manifestTemplates", to: "/manifest-templates" },
      { id: "databases", labelKey: "operatorNav.databases", to: "/databases" },
      { id: "usage", labelKey: "operatorNav.usage", to: "/usage" },
      { id: "ai", labelKey: "operatorNav.ai", to: "/ai" },
    ],
  },
  {
    id: "activity",
    labelKey: "operatorNav.group.activity",
    items: [
      { id: "audit", labelKey: "operatorNav.audit", to: "/audit" },
      { id: "notifications", labelKey: "operatorNav.notifications", to: "/notifications" },
    ],
  },
];
