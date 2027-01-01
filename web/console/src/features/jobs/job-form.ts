import { type Job, JobConcurrencyPolicy } from "@minerva/api-client";
import { parseEnvText, type Translate } from "../configs/env-text";
import { completeMounts, type MountValue } from "../volumes/model";

/** The settings as the create/update requests take them: plain values, not message instances. */
export interface JobSettingsInit {
  displayName: string;
  buildId: string;
  configRef: string;
  schedule: string;
  concurrencyPolicy: JobConcurrencyPolicy;
  startingDeadlineSeconds: number;
  activeDeadlineSeconds: number;
  backoffLimit: number;
  volumes: MountValue[];
  container: { command: string[]; args: string[]; env: { name: string; value: string }[] };
}

/** The text a user edits; converted to JobSettings only when the form is submitted. */
export interface JobFormValues {
  displayName: string;
  buildId: string;
  schedule: string;
  concurrencyPolicy: JobConcurrencyPolicy;
  configRef: string;
  /** One argv element per line. */
  command: string;
  /** One argv element per line. */
  args: string;
  /** One NAME=VALUE per line. */
  env: string;
  startingDeadlineSeconds: string;
  activeDeadlineSeconds: string;
  backoffLimit: string;
  volumes: MountValue[];
}

export const EMPTY_JOB_FORM: JobFormValues = {
  displayName: "",
  buildId: "",
  schedule: "",
  concurrencyPolicy: JobConcurrencyPolicy.FORBID,
  configRef: "",
  command: "",
  args: "",
  env: "",
  startingDeadlineSeconds: "",
  activeDeadlineSeconds: "",
  backoffLimit: "",
  volumes: [],
};

/** The fields UpdateJob is asked to change; resources are not editable here and stay as they are. */
export const JOB_UPDATE_PATHS: readonly string[] = [
  "settings.displayName",
  "settings.buildId",
  "settings.container",
  "settings.configRef",
  "settings.schedule",
  "settings.concurrencyPolicy",
  "settings.startingDeadlineSeconds",
  "settings.activeDeadlineSeconds",
  "settings.backoffLimit",
  "settings.volumes",
];

// 0 means "server default" for the deadlines and "no retry" for the backoff limit; an empty box says the same.
const numberText = (n: number | undefined): string => (n ? String(n) : "");

export function formFromJob(job: Job): JobFormValues {
  const settings = job.settings;
  return {
    displayName: settings?.displayName ?? "",
    buildId: settings?.buildId ?? "",
    schedule: settings?.schedule ?? "",
    concurrencyPolicy: settings?.concurrencyPolicy || JobConcurrencyPolicy.FORBID,
    configRef: settings?.configRef ?? "",
    command: (settings?.container?.command ?? []).join("\n"),
    args: (settings?.container?.args ?? []).join("\n"),
    env: (settings?.container?.env ?? []).map((variable) => `${variable.name}=${variable.value}`).join("\n"),
    startingDeadlineSeconds: numberText(settings?.startingDeadlineSeconds),
    activeDeadlineSeconds: numberText(settings?.activeDeadlineSeconds),
    backoffLimit: numberText(settings?.backoffLimit),
    volumes: (settings?.volumes ?? []).map((mount) => ({ volumeId: mount.volumeId, mountPath: mount.mountPath })),
  };
}

export type JobSettingsResult = { ok: true; settings: JobSettingsInit } | { ok: false; error: string };

const lines = (text: string): string[] => text.split(/\r?\n/).filter((line) => line.trim() !== "");

function parseCount(text: string): number | null {
  if (text.trim() === "") return 0;
  const value = Number(text);
  return Number.isInteger(value) && value >= 0 ? value : null;
}

/** Validates only what the server cannot report per field (syntax); ranges are the server's call. */
export function toJobSettings(values: JobFormValues, t: Translate): JobSettingsResult {
  const env = parseEnvText(values.env, t);
  if (!env.ok) return { ok: false, error: t("jobs.form.envInvalid", { error: env.error }) };

  const counts = {
    startingDeadlineSeconds: parseCount(values.startingDeadlineSeconds),
    activeDeadlineSeconds: parseCount(values.activeDeadlineSeconds),
    backoffLimit: parseCount(values.backoffLimit),
  };
  const bad = (Object.keys(counts) as (keyof typeof counts)[]).find((key) => counts[key] === null);
  if (bad !== undefined)
    return { ok: false, error: t("jobs.form.countInvalid", { field: t(`jobs.form.count.${bad}`) }) };

  return {
    ok: true,
    settings: {
      displayName: values.displayName.trim(),
      buildId: values.buildId,
      configRef: values.configRef,
      schedule: values.schedule.trim(),
      concurrencyPolicy: values.concurrencyPolicy,
      startingDeadlineSeconds: counts.startingDeadlineSeconds ?? 0,
      activeDeadlineSeconds: counts.activeDeadlineSeconds ?? 0,
      backoffLimit: counts.backoffLimit ?? 0,
      volumes: completeMounts(values.volumes),
      container: { command: lines(values.command), args: lines(values.args), env: env.pairs },
    },
  };
}
