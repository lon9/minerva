import { useAuth } from "@minerva/auth";
import { useTranslation } from "@minerva/i18n";
import { LoadError } from "@minerva/shell";
import { PageHeader } from "@minerva/ui";
import { useQuery } from "@tanstack/react-query";
import React, { useMemo, useState } from "react";
import { DagCanvas } from "../../components/dag/dag-canvas";
import { buildOperatorApiClients } from "../../lib/operator-api-clients";
import { buildServiceGraph } from "./model";

export default function ServiceGraphFeature(): React.ReactElement {
  const { t } = useTranslation();
  const auth = useAuth();
  const apiClients = buildOperatorApiClients(auth);
  const [collapseIamEdges, setCollapseIamEdges] = useState(true);

  const servicesQuery = useQuery({
    queryKey: ["registered-services"],
    queryFn: () => apiClients.iamPlatformAdmin.listRegisteredServices({}),
  });

  const graph = useMemo(
    () => buildServiceGraph(servicesQuery.data?.services ?? [], { collapseIamEdges }),
    [servicesQuery.data, collapseIamEdges],
  );

  const loadFailed = servicesQuery.isError;

  return (
    <div className="p-8 space-y-6">
      <PageHeader title={t("serviceGraph.title")} description={t("serviceGraph.description")} />

      <div className="flex flex-wrap items-end gap-6">
        <label className="flex items-center gap-2 pb-2 text-sm">
          <input type="checkbox" checked={collapseIamEdges} onChange={(e) => setCollapseIamEdges(e.target.checked)} />
          {t("serviceGraph.foldIam")}
        </label>
      </div>

      {loadFailed ? (
        <LoadError
          title={t("serviceGraph.loadFailed")}
          error={servicesQuery.error}
          onRetry={() => servicesQuery.refetch()}
        />
      ) : null}

      <p className="text-sm text-muted-foreground">{t("serviceGraph.legend")}</p>

      <DagCanvas
        nodes={graph.nodes}
        edges={graph.edges}
        heightClassName="h-[calc(100vh-18rem)] min-h-[32rem]"
        emptyMessage={servicesQuery.data ? t("serviceGraph.empty") : t("serviceGraph.loading")}
      />
    </div>
  );
}
