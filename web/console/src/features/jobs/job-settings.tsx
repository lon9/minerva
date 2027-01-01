import { getErrorMessage } from "@minerva/api-client";
import { useTranslation } from "@minerva/i18n";
import { Button, ConfirmDialog, useToast } from "@minerva/ui";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import React, { useState } from "react";
import { useNavigate } from "react-router-dom";
import { useCurrentProject } from "../../lib/current-project-context";
import { useScopePaths } from "../../lib/routing/scope-paths";
import { SettingsSection } from "../../lib/settings-section";
import { nameWithShortId } from "../../lib/short-id";
import { invalidateJobs, useJobContext } from "./job-context";
import { formFromJob, JOB_UPDATE_PATHS, type JobFormValues, toJobSettings } from "./job-form";
import { JobFormFields } from "./job-form-fields";
import { jobTitle } from "./job-status";

/** The Job's editable settings and its delete button. Authorization is the server's call. */
export function JobSettings(): React.ReactElement {
  const { t } = useTranslation();
  const { toast } = useToast();
  const navigate = useNavigate();
  const queryClient = useQueryClient();
  const paths = useScopePaths();
  const { projectId, environmentId } = useCurrentProject();
  const { job, apiClients } = useJobContext();
  const [values, setValues] = useState<JobFormValues>(() => formFromJob(job));
  const [error, setError] = useState("");
  const [confirmingDelete, setConfirmingDelete] = useState(false);
  const target = { projectId, environmentId, jobId: job.jobId };

  const saveMutation = useMutation({
    mutationFn: async () => {
      const parsed = toJobSettings(values, t);
      if (!parsed.ok) throw new Error(parsed.error);
      // The etag read with the Job makes the server refuse the save if someone changed it since.
      return await apiClients.jobAdmin.updateJob({
        ...target,
        resource: { etag: job.etag, settings: parsed.settings },
        updateMask: { paths: [...JOB_UPDATE_PATHS] },
      });
    },
    onSuccess: () => {
      setError("");
      toast({ title: t("jobs.settings.saved") });
      return invalidateJobs(queryClient);
    },
    onError: (err) => setError(getErrorMessage(err, t("jobs.settings.saveFailed"))),
  });

  const deleteMutation = useMutation({
    mutationFn: async () => await apiClients.jobAdmin.deleteJob(target),
    onSuccess: () => {
      setConfirmingDelete(false);
      toast({ title: t("jobs.settings.danger.deleted") });
      void invalidateJobs(queryClient);
      navigate(paths.environment("jobs"));
    },
    onError: (err) => {
      setConfirmingDelete(false);
      toast({ title: getErrorMessage(err, t("jobs.settings.danger.failed")), variant: "destructive" });
    },
  });

  const title = jobTitle(job);
  const busy = saveMutation.isPending || deleteMutation.isPending;

  return (
    <div className="grid max-w-2xl gap-8">
      <SettingsSection title={t("jobs.settings.title")} description={t("jobs.settings.description")}>
        <form
          className="grid gap-4"
          aria-label={t("jobs.settings.title")}
          onSubmit={(event) => {
            event.preventDefault();
            setError("");
            saveMutation.mutate();
          }}
        >
          {error && (
            <p role="alert" className="text-sm text-destructive">
              {error}
            </p>
          )}
          <JobFormFields
            apiClients={apiClients}
            projectId={projectId}
            environmentId={environmentId}
            values={values}
            onChange={(patch) => setValues((current) => ({ ...current, ...patch }))}
          />
          <div>
            <Button type="submit" disabled={busy || values.displayName.trim() === "" || values.buildId === ""}>
              {t("jobs.settings.save")}
            </Button>
          </div>
        </form>
      </SettingsSection>

      <SettingsSection title={t("jobs.settings.danger.title")} description={t("jobs.settings.danger.description")}>
        <Button variant="destructive" disabled={busy} onClick={() => setConfirmingDelete(true)}>
          {t("jobs.settings.danger.delete")}
        </Button>
      </SettingsSection>

      <ConfirmDialog
        open={confirmingDelete}
        onOpenChange={setConfirmingDelete}
        title={t("jobs.settings.danger.confirmTitle")}
        description={t("jobs.settings.danger.confirmDescription", { name: nameWithShortId(title, job.jobId) })}
        confirmLabel={t("jobs.settings.danger.confirm")}
        cancelLabel={t("common.cancel")}
        confirmText={title}
        typeToConfirmLabel={t("jobs.settings.danger.typeToConfirm", { name: title })}
        pending={deleteMutation.isPending}
        onConfirm={() => deleteMutation.mutate()}
      />
    </div>
  );
}
