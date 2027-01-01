import { useTranslation } from "@minerva/i18n";
import { Card, CardContent } from "@minerva/ui";
import React from "react";
import { useKVContext } from "./kv-context";
import { KVStatusBadge } from "./kv-status";
import { endpointLabel, evictionKey, planLabel, statusProblem } from "./model";

function Fact({ label, children }: { label: string; children: React.ReactNode }): React.ReactElement {
  return (
    <div>
      <dt className="text-sm text-muted-foreground">{label}</dt>
      <dd className="mt-0.5 text-sm font-medium">{children}</dd>
    </div>
  );
}

export function KVOverview(): React.ReactElement {
  const { t } = useTranslation();
  const { store } = useKVContext();
  const endpoint = endpointLabel(store);
  const problem = statusProblem(store);

  return (
    <div className="grid gap-4">
      <p className="text-sm text-warning">{t("kv.volatileNotice")}</p>
      <Card>
        <CardContent className="pt-6">
          <dl className="grid gap-4 sm:grid-cols-2 lg:grid-cols-3">
            <Fact label={t("kv.overview.endpoint")}>
              {endpoint || <span className="text-muted-foreground">{t("kv.overview.noEndpoint")}</span>}
            </Fact>
            <Fact label={t("kv.overview.plan")}>{planLabel(store.plan)}</Fact>
            <Fact label={t("kv.overview.eviction")}>{t(`kv.eviction.${evictionKey(store.evictionPolicy)}`)}</Fact>
            <Fact label={t("kv.overview.status")}>
              <div className="grid gap-1">
                <KVStatusBadge store={store} />
                <span className={problem === "" ? "text-muted-foreground" : "text-warning"}>
                  {problem || t("kv.overview.noReason")}
                </span>
              </div>
            </Fact>
          </dl>
        </CardContent>
      </Card>
    </div>
  );
}
