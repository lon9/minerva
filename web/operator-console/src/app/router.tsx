import { RequireAuth } from "@minerva/auth";
import { NotFoundPage, RouteErrorPage, RouteFallback } from "@minerva/shell";
import { lazy, Suspense } from "react";
import { createBrowserRouter, type RouteObject } from "react-router-dom";
import { RequireOperator } from "./require-operator";
import { AppShell } from "./shell";

const LoginPage = lazy(() => import("../features/auth/login-page").then((m) => ({ default: m.LoginPage })));
const CallbackPage = lazy(() => import("../features/auth/callback-page").then((m) => ({ default: m.CallbackPage })));
const LogoutPage = lazy(() => import("../features/auth/logout-page").then((m) => ({ default: m.LogoutPage })));
const DashboardFeature = lazy(() => import("../features/dashboard"));
const AccessRequestFeature = lazy(() => import("../features/access-requests"));
const OperatorsFeature = lazy(() => import("../features/operators"));
const TrustedSystemServicesFeature = lazy(() => import("../features/trusted-system-services"));
const IdentityProvidersFeature = lazy(() => import("../features/identity-providers"));
const ClustersFeature = lazy(() => import("../features/clusters"));
const ProjectDeletionsFeature = lazy(() => import("../features/project-deletions"));
const ProjectDeletionDetailFeature = lazy(() => import("../features/project-deletions/detail"));
const OrphanedResourcesFeature = lazy(() => import("../features/orphaned-resources"));
const CustomDomainsFeature = lazy(() => import("../features/custom-domains"));
const ManifestTemplatesFeature = lazy(() => import("../features/manifest-templates"));
const DatabasesFeature = lazy(() => import("../features/databases"));
const UsageFeature = lazy(() => import("../features/usage"));
const AiFeature = lazy(() => import("../features/ai"));
const ServiceGraphFeature = lazy(() => import("../features/service-graph"));
const NotificationsFeature = lazy(() => import("../features/notifications"));
const AuditFeature = lazy(() => import("../features/audit"));
const DocsFeature = lazy(() => import("../features/docs"));

export const routes: RouteObject[] = [
  {
    path: "/",
    element: (
      <RequireAuth>
        <RequireOperator />
      </RequireAuth>
    ),
    children: [
      {
        element: <AppShell />,
        errorElement: <RouteErrorPage />,
        children: [
          {
            index: true,
            element: <DashboardFeature />,
          },
          {
            path: "access-requests",
            element: <AccessRequestFeature />,
          },
          {
            path: "operators",
            element: <OperatorsFeature />,
          },
          {
            path: "trusted-system-services",
            element: <TrustedSystemServicesFeature />,
          },
          {
            path: "identity-providers",
            element: <IdentityProvidersFeature />,
          },
          {
            path: "services/graph",
            element: <ServiceGraphFeature />,
          },
          {
            path: "clusters",
            element: <ClustersFeature />,
          },
          {
            path: "project-deletions",
            element: <ProjectDeletionsFeature />,
          },
          {
            path: "project-deletions/:projectId",
            element: <ProjectDeletionDetailFeature />,
          },
          {
            path: "orphaned-resources",
            element: <OrphanedResourcesFeature />,
          },
          {
            path: "custom-domains",
            element: <CustomDomainsFeature />,
          },
          {
            path: "manifest-templates",
            element: <ManifestTemplatesFeature />,
          },
          {
            path: "databases",
            element: <DatabasesFeature />,
          },
          {
            path: "usage",
            element: <UsageFeature />,
          },
          {
            path: "ai",
            element: <AiFeature />,
          },
          {
            path: "notifications",
            element: <NotificationsFeature />,
          },
          {
            path: "audit",
            element: <AuditFeature />,
          },
          { path: "*", element: <NotFoundPage /> },
        ],
      },
    ],
  },
  {
    path: "/docs/*",
    element: (
      <Suspense fallback={<RouteFallback />}>
        <DocsFeature />
      </Suspense>
    ),
  },
  {
    path: "/login",
    element: (
      <Suspense fallback={<RouteFallback />}>
        <LoginPage />
      </Suspense>
    ),
  },
  {
    path: "/auth/callback",
    element: (
      <Suspense fallback={<RouteFallback />}>
        <CallbackPage />
      </Suspense>
    ),
  },
  {
    path: "/logout",
    element: (
      <Suspense fallback={<RouteFallback />}>
        <LogoutPage />
      </Suspense>
    ),
  },
];

export const router = createBrowserRouter(routes, {
  basename: "/",
}) as ReturnType<typeof createBrowserRouter>;
