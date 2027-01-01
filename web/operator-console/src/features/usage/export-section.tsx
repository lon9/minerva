import { Granularity, getErrorMessage, type OperatorApiClients, type UsageRecord } from "@minerva/api-client";
import { useTranslation } from "@minerva/i18n";
import { Button, FormField, Input, Select, useToast } from "@minerva/ui";
import { useMutation } from "@tanstack/react-query";
import React, { useState } from "react";
import { type RangeKey, usageRecordsToCsv } from "./model";
import { RangeSelect, timeRange } from "./usage-shared";

function download(filename: string, content: string): void {
  const url = URL.createObjectURL(new Blob([content], { type: "text/csv" }));
  const link = document.createElement("a");
  link.href = url;
  link.download = filename;
  link.click();
  URL.revokeObjectURL(url);
}

/** Audited CSV export of every tenant's usage rows: a reason is mandatory and goes to the audit log. */
export function ExportSection({ api }: { api: OperatorApiClients["meteringPlatform"] }): React.ReactElement {
  const { t } = useTranslation();
  const { toast } = useToast();
  const [reason, setReason] = useState("");
  const [granularity, setGranularity] = useState<Granularity>(Granularity.DAY);
  const [range, setRange] = useState<RangeKey>("30d");
  const [organizationId, setOrganizationId] = useState("");
  const [projectId, setProjectId] = useState("");

  const exportMutation = useMutation({
    mutationFn: async () => {
      const records: UsageRecord[] = [];
      const stream = api.exportUsage({
        ...timeRange(range),
        granularity,
        reason: reason.trim(),
        organizationId: organizationId.trim(),
        projectId: projectId.trim(),
      });
      for await (const batch of stream) records.push(...batch.records);
      download(`usage-${range}.csv`, usageRecordsToCsv(records));
      return records.length;
    },
    onSuccess: (count) => toast({ title: t("operatorUsage.export.done", { count }) }),
    onError: (error) =>
      toast({ title: getErrorMessage(error, t("operatorUsage.export.failed")), variant: "destructive" }),
  });

  const granularityOptions = [
    { value: String(Granularity.DAY), label: t("operatorUsage.export.day") },
    { value: String(Granularity.HOUR), label: t("operatorUsage.export.hour") },
  ];

  return (
    <section aria-label={t("operatorUsage.export.title")} className="space-y-3">
      <h2 className="text-xl font-semibold">{t("operatorUsage.export.title")}</h2>
      <p className="text-sm text-muted-foreground">{t("operatorUsage.export.description")}</p>
      <div className="flex flex-wrap items-end gap-3">
        <div className="w-64">
          <FormField label={t("operatorUsage.export.reason")}>
            {(controlProps) => <Input {...controlProps} value={reason} onChange={(e) => setReason(e.target.value)} />}
          </FormField>
        </div>
        <div className="w-56">
          <FormField label={t("operatorUsage.export.granularity")}>
            {(controlProps) => (
              <Select
                {...controlProps}
                options={granularityOptions}
                value={String(granularity)}
                onValueChange={(value) => setGranularity(Number(value) as Granularity)}
              />
            )}
          </FormField>
        </div>
        <div className="w-56">
          <RangeSelect label={t("operatorUsage.export.range")} value={range} onChange={setRange} />
        </div>
        <div className="w-56">
          <FormField label={t("operatorUsage.export.filterOrganization")}>
            {(controlProps) => (
              <Input {...controlProps} value={organizationId} onChange={(e) => setOrganizationId(e.target.value)} />
            )}
          </FormField>
        </div>
        <div className="w-56">
          <FormField label={t("operatorUsage.export.filterProject")}>
            {(controlProps) => (
              <Input {...controlProps} value={projectId} onChange={(e) => setProjectId(e.target.value)} />
            )}
          </FormField>
        </div>
        <Button disabled={reason.trim() === "" || exportMutation.isPending} onClick={() => exportMutation.mutate()}>
          {t("operatorUsage.export.button")}
        </Button>
      </div>
    </section>
  );
}
