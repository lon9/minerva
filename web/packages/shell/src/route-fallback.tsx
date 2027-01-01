import { useTranslation } from "@minerva/i18n";
import { Button, buttonVariants, Skeleton } from "@minerva/ui";
import React from "react";
import { isRouteErrorResponse, Link, useRouteError } from "react-router-dom";

/** Shared Suspense fallback for lazily loaded routes: a page-shaped placeholder instead of bare text. */
export function RouteFallback(): React.ReactElement {
  const { t } = useTranslation();
  return (
    <div role="status" aria-label={t("common.loading")} className="space-y-4 p-8">
      <Skeleton className="h-8 w-64" />
      <Skeleton className="h-4 w-full max-w-xl" />
      <Skeleton className="h-4 w-full max-w-lg" />
    </div>
  );
}

export function NotFoundPage(): React.ReactElement {
  const { t } = useTranslation();
  return (
    <div className="mx-auto max-w-lg p-8 text-center">
      <h1 className="mb-2 text-2xl font-semibold">{t("errors.notFoundTitle")}</h1>
      <p className="mb-6 text-muted-foreground">{t("errors.notFoundBody")}</p>
      <Link to="/" className={buttonVariants()}>
        {t("errors.goHome")}
      </Link>
    </div>
  );
}

/**
 * The router's error boundary: an exception thrown while rendering a route
 * shows this inside the shell rather than a blank screen.
 */
export function RouteErrorPage(): React.ReactElement {
  const error = useRouteError();
  const { t } = useTranslation();
  if (isRouteErrorResponse(error) && error.status === 404) return <NotFoundPage />;
  return (
    <div role="alert" className="mx-auto max-w-lg p-8 text-center">
      <h1 className="mb-2 text-2xl font-semibold">{t("common.error")}</h1>
      <p className="mb-6 break-words text-sm text-muted-foreground">
        {error instanceof Error ? error.message : String(error)}
      </p>
      <Button onClick={() => window.location.reload()}>{t("errors.retry")}</Button>
    </div>
  );
}
