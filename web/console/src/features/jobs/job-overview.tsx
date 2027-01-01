import { JobConcurrencyPolicy } from "@minerva/api-client";
import { useTranslation } from "@minerva/i18n";
import { TimestampCell } from "@minerva/shell";
import React from "react";
import { ManagedBy } from "../../lib/managed-by";
import { statusDetail } from "../../lib/resource-status";
import { useJobContext } from "./job-context";

const POLICY_KEYS: Partial<Record<JobConcurrencyPolicy, string>> = {
  [JobConcurrencyPolicy.FORBID]: "forbid",
  [JobConcurrencyPolicy.ALLOW]: "allow",
};

function Field({ label, children }: { label: string; children: React.ReactNode }): React.ReactElement {
  return (
    <div className="grid gap-1">
      <dt className="text-sm text-muted-foreground">{label}</dt>
      <dd className="text-sm">{children}</dd>
    </div>
  );
}

const mono = (value: string): React.ReactElement => <span className="break-all font-mono text-xs">{value}</span>;

export function JobOverview(): React.ReactElement {
  const { t } = useTranslation();
  const { job } = useJobContext();
  const settings = job.settings;
  const none = <span className="text-muted-foreground">—</span>;
  const policy = POLICY_KEYS[settings?.concurrencyPolicy ?? JobConcurrencyPolicy.UNSPECIFIED] ?? "forbid";
  const env = settings?.container?.env ?? [];
  const detail = statusDetail(job.status);

  return (
    <div className="grid gap-6">
      <dl className="grid gap-4 sm:grid-cols-2">
        <Field label={t("jobs.fields.build")}>{settings?.buildId ? mono(settings.buildId) : none}</Field>
        <Field label={t("jobs.fields.schedule")}>
          {settings?.schedule ? mono(settings.schedule) : t("jobs.manualOnly")}
        </Field>
        <Field label={t("jobs.fields.concurrencyPolicy")}>{t(`jobs.concurrency.${policy}`)}</Field>
        <Field label={t("jobs.fields.configRef")}>{settings?.configRef ? mono(settings.configRef) : none}</Field>
        <Field label={t("jobs.fields.activeDeadline")}>
          {t("jobs.seconds", { count: settings?.activeDeadlineSeconds ?? 0 })}
        </Field>
        <Field label={t("jobs.fields.startingDeadline")}>
          {t("jobs.seconds", { count: settings?.startingDeadlineSeconds ?? 0 })}
        </Field>
        <Field label={t("jobs.fields.backoffLimit")}>{settings?.backoffLimit ?? 0}</Field>
        <Field label={t("jobs.fields.command")}>
          {settings?.container?.command.length ? mono(settings.container.command.join(" ")) : none}
        </Field>
        <Field label={t("jobs.fields.args")}>
          {settings?.container?.args.length ? mono(settings.container.args.join(" ")) : none}
        </Field>
        <Field label={t("common.managedBy")}>
          <ManagedBy labels={job.labels} />
        </Field>
        <Field label={t("jobs.columns.lastSchedule")}>
          <TimestampCell timestamp={job.lastScheduleTime} />
        </Field>
        <Field label={t("jobs.columns.lastSuccess")}>
          <TimestampCell timestamp={job.lastSuccessTime} />
        </Field>
        <Field label={t("common.created")}>
          <TimestampCell timestamp={job.createTime} />
        </Field>
        {detail && <Field label={t("jobs.fields.statusDetail")}>{detail}</Field>}
      </dl>
      <section className="grid gap-2">
        <h2 className="text-sm font-medium">{t("jobs.fields.env")}</h2>
        {env.length === 0 ? (
          <p className="text-sm text-muted-foreground">{t("jobs.noEnv")}</p>
        ) : (
          <ul className="grid gap-1">
            {env.map((variable) => (
              <li key={variable.name}>{mono(`${variable.name}=${variable.value}`)}</li>
            ))}
          </ul>
        )}
      </section>
    </div>
  );
}
