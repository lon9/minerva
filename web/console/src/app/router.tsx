import { RequireAuth } from "@minerva/auth";
import { NotFoundPage, RouteErrorPage, RouteFallback } from "@minerva/shell";
import { lazy, Suspense } from "react";
import { createBrowserRouter, Navigate, type RouteObject } from "react-router-dom";
import { NoEnvironmentRoute } from "../features/environments/environment-gate";
import { HomeRedirect } from "./home-redirect";
import { EnvironmentScope, OrganizationScope, ProjectScope } from "./scope/scope-layouts";
import { AppShell } from "./shell";

// Lazy-load feature modules per design doc 7.1
const LoginPage = lazy(() => import("../features/auth/login-page").then((m) => ({ default: m.LoginPage })));
const CallbackPage = lazy(() => import("../features/auth/callback-page").then((m) => ({ default: m.CallbackPage })));
const LogoutPage = lazy(() => import("../features/auth/logout-page").then((m) => ({ default: m.LogoutPage })));
const IamFeature = lazy(() => import("../features/iam"));
const AccountFeature = lazy(() => import("../features/account"));
const DashboardFeature = lazy(() => import("../features/dashboard"));
const ProjectsFeature = lazy(() => import("../features/projects"));
const EnvironmentsFeature = lazy(() => import("../features/environments"));
const TasksFeature = lazy(() => import("../features/tasks"));
const DocsFeature = lazy(() => import("../features/docs"));
const AuditFeature = lazy(() => import("../features/audit"));
const NotificationsFeature = lazy(() => import("../features/notifications"));
const UsageFeature = lazy(() => import("../features/usage"));
const ApplicationsFeature = lazy(() => import("../features/applications"));
const ServicesFeature = lazy(() => import("../features/services"));
const JobsFeature = lazy(() => import("../features/jobs"));
const BuildsFeature = lazy(() => import("../features/builds"));
const GitCredentialsFeature = lazy(() => import("../features/git-credentials"));
const ReleasesFeature = lazy(() => import("../features/releases"));
const ConfigsFeature = lazy(() => import("../features/configs"));
const StorageFeature = lazy(() => import("../features/storage"));
const FunctionsFeature = lazy(() => import("../features/functions"));
const DatabasesFeature = lazy(() => import("../features/databases"));
const VolumesFeature = lazy(() => import("../features/volumes"));
const KVFeature = lazy(() => import("../features/kv"));
const WorkspacesFeature = lazy(() => import("../features/workspaces"));
const AiFeature = lazy(() => import("../features/ai"));
const ManifestsFeature = lazy(() => import("../features/manifests"));
const PubSubFeature = lazy(() => import("../features/pubsub"));
const SecretsFeature = lazy(() => import("../features/secrets"));
const RegistryFeature = lazy(() => import("../features/registry"));
const UiCatalog = lazy(() => import("@minerva/ui").then((m) => ({ default: m.UiCatalog })));
const OrganizationsFeature = lazy(() => import("../features/organizations"));

export const routes: RouteObject[] = [
  {
    path: "/",
    element: (
      <RequireAuth>
        <AppShell />
      </RequireAuth>
    ),
    errorElement: <RouteErrorPage />,
    children: [
      { index: true, element: <HomeRedirect /> },
      {
        // GitHub redirects here after the App is installed (ADR-0121); the URL is
        // registered with the App, so it stays outside the scoped tree. The
        // callback reads the Project from the signed state GitHub echoes back.
        path: "github-app/callback",
        element: <GitCredentialsFeature />,
      },
      // The signed-in user's own settings, outside any Organization.
      { path: "account/mcp-clients", element: <AccountFeature /> },
      // Organization picker
      { path: "o", element: <OrganizationsFeature /> },
      {
        path: "o/:org",
        element: <OrganizationScope />,
        children: [
          { index: true, element: <ProjectsFeature /> },
          { path: "members", element: <OrganizationsFeature /> },
          { path: "ai", element: <OrganizationsFeature /> },
          {
            path: "p/:project",
            element: <ProjectScope />,
            children: [
              { index: true, element: <DashboardFeature /> },
              { path: "environments", element: <EnvironmentsFeature /> },
              { path: "tasks", element: <TasksFeature /> },
              { path: "tasks/:taskId", element: <TasksFeature /> },
              { path: "services", element: <ServicesFeature /> },
              { path: "no-environment/:pageId", element: <NoEnvironmentRoute /> },
              { path: "storage/*", element: <StorageFeature /> },
              { path: "registry/*", element: <RegistryFeature /> },
              { path: "pubsub/*", element: <PubSubFeature /> },
              { path: "secrets/*", element: <SecretsFeature /> },
              { path: "ai", element: <AiFeature /> },
              { path: "manifests", element: <ManifestsFeature /> },
              { path: "iam/*", element: <IamFeature /> },
              { path: "audit", element: <AuditFeature /> },
              { path: "usage", element: <UsageFeature /> },
              { path: "notifications", element: <NotificationsFeature /> },
              {
                path: "e/:env",
                element: <EnvironmentScope />,
                children: [
                  { index: true, element: <Navigate to="applications" replace /> },
                  { path: "applications/*", element: <ApplicationsFeature /> },
                  { path: "functions/*", element: <FunctionsFeature /> },
                  { path: "databases/*", element: <DatabasesFeature /> },
                  { path: "kv/*", element: <KVFeature /> },
                  { path: "volumes", element: <VolumesFeature /> },
                  { path: "workspaces", element: <WorkspacesFeature /> },
                  { path: "jobs/*", element: <JobsFeature /> },
                  { path: "builds", element: <BuildsFeature /> },
                  { path: "releases", element: <ReleasesFeature /> },
                  { path: "configs", element: <ConfigsFeature /> },
                  { path: "git-credentials", element: <GitCredentialsFeature /> },
                ],
              },
            ],
          },
        ],
      },
      // Old flat URLs are not redirected (pre-release); they land here.
      { path: "*", element: <NotFoundPage /> },
    ],
  },
  // Living reference for @minerva/ui; stripped from production builds.
  ...(import.meta.env.DEV
    ? [
        {
          path: "/__catalog",
          element: (
            <Suspense fallback={<RouteFallback />}>
              <UiCatalog />
            </Suspense>
          ),
        },
      ]
    : []),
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
