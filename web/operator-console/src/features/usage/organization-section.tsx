import type { MeterTotal, OperatorApiClients } from "@minerva/api-client";
import { useTranslation } from "@minerva/i18n";
import { LoadError, useQueryParam } from "@minerva/shell";
import { Button, FormField, Input, Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@minerva/ui";
import { useQuery } from "@tanstack/react-query";
import React, { useState } from "react";
import { formatQuantity } from "./model";
import { RangeSelect, rangeFromParam, timeRange } from "./usage-shared";

function MeterTotalsTable({ label, totals }: { label: string; totals: MeterTotal[] }): React.ReactElement {
  const { t } = useTranslation();
  return (
    <Table aria-label={label}>
      <TableHeader>
        <TableRow>
          <TableHead>{t("operatorUsage.meter")}</TableHead>
          <TableHead>{t("operatorUsage.usage")}</TableHead>
          <TableHead>{t("operatorUsage.missingHours")}</TableHead>
        </TableRow>
      </TableHeader>
      <TableBody>
        {totals.map((total) => (
          <TableRow key={total.meter}>
            <TableCell className="font-mono text-sm">{total.meter}</TableCell>
            <TableCell>{formatQuantity(total.unit, total.quantity, t("operatorUsage.noCompleteData"))}</TableCell>
            <TableCell>{total.incompleteHours}</TableCell>
          </TableRow>
        ))}
      </TableBody>
    </Table>
  );
}

/** One Organization's totals and per-Project usage; the lookup (`?org=`, `?orgRange=`) lives in the URL. */
export function OrganizationSection({ api }: { api: OperatorApiClients["meteringPlatform"] }): React.ReactElement {
  const { t } = useTranslation();
  const [organizationId, setOrganizationId] = useQueryParam("org");
  const [rangeParam, setRangeParam] = useQueryParam("orgRange");
  const [draft, setDraft] = useState(organizationId);
  const range = rangeFromParam(rangeParam);

  const query = useQuery({
    queryKey: ["metering-organization", organizationId, range],
    queryFn: () => api.getOrganizationUsage({ organizationId, ...timeRange(range) }),
    enabled: organizationId !== "",
    refetchOnWindowFocus: false,
  });

  return (
    <section aria-label={t("operatorUsage.org.title")} className="space-y-3">
      <h2 className="text-xl font-semibold">{t("operatorUsage.org.title")}</h2>
      <form
        className="flex flex-wrap items-end gap-3"
        onSubmit={(e) => {
          e.preventDefault();
          setOrganizationId(draft.trim());
        }}
      >
        <div className="w-64">
          <FormField label={t("operatorUsage.organizationId")}>
            {(controlProps) => <Input {...controlProps} value={draft} onChange={(e) => setDraft(e.target.value)} />}
          </FormField>
        </div>
        <div className="w-56">
          <RangeSelect
            label={t("operatorUsage.rangeLabel")}
            value={range}
            onChange={(next) => setRangeParam(next === "30d" ? "" : next)}
          />
        </div>
        <Button type="submit">{t("operatorUsage.org.lookUp")}</Button>
      </form>
      {query.isError ? (
        <LoadError title={t("operatorUsage.org.loadFailed")} error={query.error} onRetry={() => query.refetch()} />
      ) : null}
      {query.data ? (
        <div className="space-y-4">
          <MeterTotalsTable label={t("operatorUsage.org.totals")} totals={query.data.totals} />
          {query.data.projects.map((p) => (
            <div key={p.projectId}>
              <h3 className="mb-1 font-mono text-sm">{p.projectId}</h3>
              <MeterTotalsTable
                label={t("operatorUsage.org.projectUsage", { projectId: p.projectId })}
                totals={p.meters}
              />
            </div>
          ))}
        </div>
      ) : null}
    </section>
  );
}
