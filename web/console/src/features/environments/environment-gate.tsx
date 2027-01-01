import { useTranslation } from "@minerva/i18n";
import { NotFoundPage } from "@minerva/shell";
import React from "react";
import { Link, useParams } from "react-router-dom";
import { useScopePaths } from "../../lib/routing/scope-paths";

/**
 * What an Environment-scoped page shows while the Project has no Environment:
 * the same notice as ServiceGate, pointing to the Environments page. The nav
 * links here (`no-environment/:pageId`) instead of to a page under `/e/:env`.
 */
export function NoEnvironmentPage({ pageId }: { pageId: string }): React.ReactElement {
  const { t } = useTranslation();
  const paths = useScopePaths();
  const label = t(`nav.${pageId}`);
  return (
    <div className="p-8">
      <h1 className="text-2xl font-bold mb-6">{label}</h1>
      <div className="p-4 border border-warning/40 bg-warning-muted rounded text-warning" role="status">
        <p>{t("environmentGate.required", { label })}</p>
        <p className="mt-2">
          <Link to={paths.project("environments")} className="underline font-medium">
            {t("environmentGate.openEnvironments")}
          </Link>
        </p>
      </div>
    </div>
  );
}

const ENVIRONMENT_PAGE_IDS: ReadonlySet<string> = new Set([
  "applications",
  "functions",
  "builds",
  "releases",
  "configs",
  "gitCredentials",
  "databases",
]);

export function NoEnvironmentRoute(): React.ReactElement {
  const { pageId = "" } = useParams();
  return ENVIRONMENT_PAGE_IDS.has(pageId) ? <NoEnvironmentPage pageId={pageId} /> : <NotFoundPage />;
}
