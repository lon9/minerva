import { type ApiClients, getErrorMessage } from "@minerva/api-client";
import { useTranslation } from "@minerva/i18n";
import { Button, Dialog, DialogContent, DialogHeader, DialogTitle, FormField, Input, useToast } from "@minerva/ui";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import React, { useState } from "react";
import { useNavigate } from "react-router-dom";
import { useCurrentProject } from "../../lib/current-project-context";
import { retryOnUnavailable } from "../../lib/retry-on-unavailable";
import { useScopePaths } from "../../lib/routing/scope-paths";
import { formatScopedParam } from "../../lib/routing/scoped-id";
import { invalidateJobs } from "./job-context";
import { EMPTY_JOB_FORM, type JobFormValues, toJobSettings } from "./job-form";
import { JobFormFields } from "./job-form-fields";
import { jobTitle } from "./job-status";

// The first CreateJob in an Environment answers UNAVAILABLE until the Orchestrator has
// created its Namespace, which takes a few seconds.
const CREATE_RETRY = { attempts: 8, delayMs: 250 };

interface JobCreateDialogProps {
  apiClients: ApiClients;
  open: boolean;
  onOpenChange: (open: boolean) => void;
}

export function JobCreateDialog({ apiClients, open, onOpenChange }: JobCreateDialogProps): React.ReactElement {
  const { t } = useTranslation();
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent aria-describedby={undefined} className="max-h-[90vh] overflow-y-auto">
        {/* Mounted only while open, so every opening starts from an empty form. */}
        <JobCreateForm apiClients={apiClients} title={t("jobs.create")} onClose={() => onOpenChange(false)} />
      </DialogContent>
    </Dialog>
  );
}

function JobCreateForm({
  apiClients,
  title,
  onClose,
}: {
  apiClients: ApiClients;
  title: string;
  onClose: () => void;
}): React.ReactElement {
  const { t } = useTranslation();
  const { toast } = useToast();
  const navigate = useNavigate();
  const queryClient = useQueryClient();
  const paths = useScopePaths();
  const { projectId, environmentId } = useCurrentProject();
  const [name, setName] = useState("");
  const [values, setValues] = useState<JobFormValues>(EMPTY_JOB_FORM);
  const [error, setError] = useState("");

  const createMutation = useMutation({
    mutationFn: async () => {
      const parsed = toJobSettings(values, t);
      if (!parsed.ok) throw new Error(parsed.error);
      return await retryOnUnavailable(
        async () => await apiClients.jobAdmin.createJob({ projectId, environmentId, name, settings: parsed.settings }),
        CREATE_RETRY,
      );
    },
    onSuccess: (created) => {
      onClose();
      toast({ title: t("jobs.created") });
      void invalidateJobs(queryClient);
      navigate(paths.environment(`jobs/${formatScopedParam(jobTitle(created), created.jobId)}`));
    },
    onError: (err) => setError(getErrorMessage(err, t("jobs.createFailed"))),
  });

  const canSubmit = name !== "" && values.displayName.trim() !== "" && values.buildId !== "";

  return (
    <form
      className="grid gap-4"
      onSubmit={(event) => {
        event.preventDefault();
        setError("");
        createMutation.mutate();
      }}
    >
      <DialogHeader>
        <DialogTitle>{title}</DialogTitle>
      </DialogHeader>
      {error && (
        <p role="alert" className="text-sm text-destructive">
          {error}
        </p>
      )}
      <FormField label={t("jobs.form.name")} hint={t("jobs.form.nameHint")}>
        {(controlProps) => (
          <Input
            {...controlProps}
            value={name}
            maxLength={40}
            autoComplete="off"
            onChange={(e) => setName(e.target.value)}
          />
        )}
      </FormField>
      <JobFormFields
        apiClients={apiClients}
        projectId={projectId}
        environmentId={environmentId}
        values={values}
        onChange={(patch) => setValues((current) => ({ ...current, ...patch }))}
      />
      <div className="flex justify-end gap-2">
        <Button type="button" variant="outline" onClick={onClose}>
          {t("common.cancel")}
        </Button>
        <Button type="submit" disabled={!canSubmit || createMutation.isPending}>
          {t("common.create")}
        </Button>
      </div>
    </form>
  );
}
