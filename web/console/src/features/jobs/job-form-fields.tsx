import { type ApiClients, JobConcurrencyPolicy } from "@minerva/api-client";
import { currentLocale, formatDateTime, useTranslation } from "@minerva/i18n";
import { timestampToDate } from "@minerva/shell";
import { FormField, Input, Select, Textarea } from "@minerva/ui";
import { useQuery } from "@tanstack/react-query";
import React from "react";
import { isAvailable } from "../../lib/resource-status";
import { shortId } from "../../lib/short-id";
import { ConfigRevisionSelect } from "../configs/config-revision-select";
import { VolumeMountsField } from "../volumes/volume-mounts-field";
import type { JobFormValues } from "./job-form";

const SHORT_COMMIT_LENGTH = 7;

interface JobFormFieldsProps {
  apiClients: ApiClients;
  projectId: string;
  environmentId: string;
  values: JobFormValues;
  onChange: (patch: Partial<JobFormValues>) => void;
}

/** The settings shared by CreateJob and UpdateJob. The Job's immutable name is the dialog's concern. */
export function JobFormFields({
  apiClients,
  projectId,
  environmentId,
  values,
  onChange,
}: JobFormFieldsProps): React.ReactElement {
  const { t } = useTranslation();

  const buildsQuery = useQuery({
    queryKey: ["builds", projectId, environmentId],
    queryFn: async () => await apiClients.buildAdmin.listBuilds({ projectId, environmentId }),
  });
  // A Job runs the image of a succeeded Build, newest first (the one just made is the usual choice).
  const succeeded = (buildsQuery.data?.builds ?? [])
    .filter((build) => isAvailable(build.status))
    .sort(
      (a, b) =>
        Number((b.startTime ?? b.createTime)?.seconds ?? 0) - Number((a.startTime ?? a.createTime)?.seconds ?? 0),
    );
  const buildOptions = succeeded.map((build) => {
    const started = build.startTime ?? build.createTime;
    return {
      value: build.buildId,
      label: t("releases.form.buildOption", {
        commit: build.resolvedCommit.slice(0, SHORT_COMMIT_LENGTH) || "—",
        time: started === undefined ? "—" : formatDateTime(timestampToDate(started), currentLocale()),
        id: shortId(build.buildId),
      }),
    };
  });
  // The Job's current Build stays selectable even when it is not in the list (still loading, or not succeeded).
  if (values.buildId !== "" && !buildOptions.some((option) => option.value === values.buildId)) {
    buildOptions.unshift({ value: values.buildId, label: shortId(values.buildId) });
  }

  const policyOptions = [
    { value: String(JobConcurrencyPolicy.FORBID), label: t("jobs.concurrency.forbid") },
    { value: String(JobConcurrencyPolicy.ALLOW), label: t("jobs.concurrency.allow") },
  ];

  return (
    <>
      <FormField label={t("jobs.form.displayName")}>
        {(controlProps) => (
          <Input
            {...controlProps}
            value={values.displayName}
            maxLength={128}
            onChange={(e) => onChange({ displayName: e.target.value })}
          />
        )}
      </FormField>

      <FormField label={t("jobs.fields.build")}>
        {(controlProps) => (
          <Select
            {...controlProps}
            placeholder={t("releases.form.buildPlaceholder")}
            options={buildOptions}
            value={values.buildId}
            onValueChange={(buildId) => onChange({ buildId })}
          />
        )}
      </FormField>

      <FormField label={t("jobs.fields.schedule")} hint={t("jobs.form.scheduleHint")}>
        {(controlProps) => (
          <Input
            {...controlProps}
            className="font-mono"
            placeholder="0 3 * * *"
            value={values.schedule}
            onChange={(e) => onChange({ schedule: e.target.value })}
          />
        )}
      </FormField>

      <FormField label={t("jobs.fields.concurrencyPolicy")}>
        {(controlProps) => (
          <Select
            {...controlProps}
            options={policyOptions}
            value={String(values.concurrencyPolicy)}
            onValueChange={(value) => onChange({ concurrencyPolicy: Number(value) as JobConcurrencyPolicy })}
          />
        )}
      </FormField>

      <FormField label={t("jobs.fields.command")} hint={t("jobs.form.linesHint")}>
        {(controlProps) => (
          <Textarea
            {...controlProps}
            className="font-mono text-xs"
            rows={2}
            value={values.command}
            onChange={(e) => onChange({ command: e.target.value })}
          />
        )}
      </FormField>

      <FormField label={t("jobs.fields.args")} hint={t("jobs.form.linesHint")}>
        {(controlProps) => (
          <Textarea
            {...controlProps}
            className="font-mono text-xs"
            rows={2}
            value={values.args}
            onChange={(e) => onChange({ args: e.target.value })}
          />
        )}
      </FormField>

      <FormField label={t("jobs.fields.env")} hint={t("jobs.form.envHint")}>
        {(controlProps) => (
          <Textarea
            {...controlProps}
            className="font-mono text-xs"
            rows={3}
            value={values.env}
            onChange={(e) => onChange({ env: e.target.value })}
          />
        )}
      </FormField>

      <ConfigRevisionSelect
        apiClients={apiClients}
        projectId={projectId}
        environmentId={environmentId}
        label={t("jobs.fields.configRef")}
        value={values.configRef}
        onChange={(configRef) => onChange({ configRef })}
      />

      <div className="grid gap-4 sm:grid-cols-3">
        <FormField label={t("jobs.fields.activeDeadline")} hint={t("jobs.form.activeDeadlineHint")}>
          {(controlProps) => (
            <Input
              {...controlProps}
              type="number"
              min={0}
              value={values.activeDeadlineSeconds}
              onChange={(e) => onChange({ activeDeadlineSeconds: e.target.value })}
            />
          )}
        </FormField>
        <FormField label={t("jobs.fields.startingDeadline")} hint={t("jobs.form.startingDeadlineHint")}>
          {(controlProps) => (
            <Input
              {...controlProps}
              type="number"
              min={0}
              value={values.startingDeadlineSeconds}
              onChange={(e) => onChange({ startingDeadlineSeconds: e.target.value })}
            />
          )}
        </FormField>
        <FormField label={t("jobs.fields.backoffLimit")} hint={t("jobs.form.backoffLimitHint")}>
          {(controlProps) => (
            <Input
              {...controlProps}
              type="number"
              min={0}
              max={6}
              value={values.backoffLimit}
              onChange={(e) => onChange({ backoffLimit: e.target.value })}
            />
          )}
        </FormField>
      </div>
      <FormField label={t("jobs.fields.volumes")}>
        {() => (
          <VolumeMountsField
            apiClients={apiClients}
            projectId={projectId}
            environmentId={environmentId}
            value={values.volumes}
            onChange={(volumes) => onChange({ volumes })}
          />
        )}
      </FormField>
    </>
  );
}
