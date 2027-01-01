import type { Application } from "@minerva/api-client";
import { useTranslation } from "@minerva/i18n";
import { buttonVariants } from "@minerva/ui";
import React from "react";
import { Link } from "react-router-dom";
import { applicationFailure } from "./application-status";

// Shown above the tabs of a failed Application so the reason, the logs and the
// rollback are one click away from any tab (DES-UX-03). The links are relative
// to the detail route, so this must render in ApplicationDetail itself.
export function ApplicationFailureAlert({ application }: { application: Application }): React.ReactElement | null {
  const { t } = useTranslation();
  const failure = applicationFailure(application);
  if (failure === undefined) return null;
  return (
    <div role="alert" className="mb-4 grid gap-2 rounded-md border border-destructive/40 bg-destructive/10 p-4 text-sm">
      <p className="font-medium text-destructive">
        {t("applications.failure.title", { name: application.displayName })}
      </p>
      {failure.reason !== "" && <p>{t("applications.failure.reason", { reason: failure.reason })}</p>}
      {failure.message !== "" && <p className="break-words text-muted-foreground">{failure.message}</p>}
      <div className="flex flex-wrap gap-2 pt-1">
        <Link to="logs" className={buttonVariants({ size: "xs", variant: "outline" })}>
          {t("applications.failure.viewLogs")}
        </Link>
        <Link to="releases" className={buttonVariants({ size: "xs", variant: "outline" })}>
          {t("applications.failure.viewReleases")}
        </Link>
      </div>
    </div>
  );
}
