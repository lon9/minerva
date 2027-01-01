import { useAuth } from "@minerva/auth";
import { useTranslation } from "@minerva/i18n";
import type { ReactElement } from "react";
import { Link, Outlet } from "react-router-dom";
import { buildOperatorApiClients } from "../lib/operator-api-clients";
import { useWhoAmI } from "./use-who-am-i";

/**
 * Route guard nested inside RequireAuth: calls WhoAmI (ADR-0023 10.7章) and
 * blocks non-operators from the rest of the app with no nav and no further
 * RPC calls. This is only a client-side mirror of WhoAmI's documented
 * purpose - the real enforcement is server-side requireOperator on every
 * other RPC (services/iam/admin/connect_platform_admin.go, extended to the
 * bootstrap/catalog RPCs too per ADR-0024).
 */
export function RequireOperator(): ReactElement {
  const auth = useAuth();
  const { t } = useTranslation();
  const apiClients = buildOperatorApiClients(auth);
  const whoAmI = useWhoAmI(apiClients);

  if (whoAmI.isLoading) {
    return <div>{t("common.loading")}</div>;
  }

  if (whoAmI.isError || !whoAmI.data?.isOperator) {
    return (
      <div className="p-8" role="alert">
        <h1 className="text-xl font-bold mb-2">{t("operator.notAnOperatorTitle")}</h1>
        <p className="text-muted-foreground">{t("operator.notAnOperatorBody")}</p>
        {/* Client-side link so the in-memory token store survives until
            LogoutPage reads the id token (see app/shell/index.tsx). */}
        <Link to="/logout" className="mt-4 inline-block text-primary hover:underline">
          {t("common.logout")}
        </Link>
      </div>
    );
  }

  return <Outlet />;
}
