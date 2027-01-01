import { useTranslation } from "@minerva/i18n";
import { buttonVariants } from "@minerva/ui";
import React from "react";
import { Link } from "react-router-dom";
import { useScopePaths } from "../../lib/routing/scope-paths";
import { ReleaseTable } from "../releases/release-table";
import { useApplicationContext } from "./application-context";

// The Application's own Releases with Promote / Rollback (DES-23 decision 5).
// Creating one, and watching across Applications, stays on the Environment's
// Releases page, which this tab links to already narrowed to this Application.
export function ApplicationReleasesTab(): React.ReactElement {
  const { t } = useTranslation();
  const paths = useScopePaths();
  const { application, apiClients } = useApplicationContext();
  return (
    <div className="grid gap-4">
      <div className="flex justify-end">
        <Link
          to={`${paths.environment("releases")}?app=${application.applicationId}`}
          className={buttonVariants({ size: "sm", variant: "outline" })}
        >
          {t("applications.releases.create")}
        </Link>
      </div>
      <ReleaseTable apiClients={apiClients} applications={[application]} />
    </div>
  );
}
