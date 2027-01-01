import { type ApiClients, getErrorMessage, type PlanManifestResponse, type Template } from "@minerva/api-client";
import { useTranslation } from "@minerva/i18n";
import { Button, PageHeader, Textarea } from "@minerva/ui";
import { useMutation, useQuery } from "@tanstack/react-query";
import React, { useState } from "react";
import { enableServiceAndSettle } from "../services/enable-service";
import { canApply } from "./model";
import { PlanRequirements } from "./plan-requirements";
import { PlanView } from "./plan-view";
import { ResultList } from "./result-list";
import { SaveTemplate } from "./save-template";
import { TemplatePanel } from "./template-panel";
import { TemplateParameters } from "./template-parameters";
import { type ManifestSource, useApplyRun } from "./use-apply-run";

interface ManifestApplyProps {
  apiClients: ApiClients;
  projectId: string;
  /** Renews the token right before applying: an apply can take minutes. */
  refreshSession: () => Promise<unknown>;
  initialManifest?: string;
}

/**
 * Review, then apply (ADR-0179). Apply is offered only for the plan on screen;
 * editing the manifest, or running an apply, drops it.
 */
export function ManifestApply({
  apiClients,
  projectId,
  refreshSession,
  initialManifest = "",
}: ManifestApplyProps): React.ReactElement {
  const { t } = useTranslation();
  const [manifest, setManifest] = useState(initialManifest);
  const [environment, setEnvironment] = useState("");
  const [values, setValues] = useState<Record<string, string>>({});
  const [plan, setPlan] = useState<PlanManifestResponse | null>(null);
  const [chosen, setChosen] = useState<Template | null>(null);
  const [parameters, setParameters] = useState<Record<string, string>>({});
  const run = useApplyRun({ apiClients, projectId, refreshSession });

  const environments = useQuery({
    queryKey: ["switcher", "environments", projectId],
    queryFn: async () => (await apiClients.projectAdmin.listEnvironments({ projectId })).environments,
  });

  const version = useQuery({
    queryKey: ["manifest-template", projectId, chosen?.templateId, chosen?.latestVersion],
    queryFn: async () => {
      const got = await apiClients.manifest.getTemplate({
        projectId,
        templateId: chosen?.templateId ?? "",
        version: chosen?.latestVersion ?? 0,
      });
      return got.version ?? null;
    },
    enabled: chosen !== null,
    retry: false,
  });

  const source = (): ManifestSource => {
    if (!chosen) return { manifest };
    // A blank input takes the template's default, so it is not sent.
    const entered = Object.fromEntries(Object.entries(parameters).filter(([, value]) => value !== ""));
    return {
      manifest: "",
      template: { templateId: chosen.templateId, version: chosen.latestVersion, parameters: entered },
    };
  };

  const review = useMutation({
    mutationFn: async () => await apiClients.manifest.planManifest({ projectId, environment, ...source() }),
    onMutate: () => {
      setPlan(null);
      run.reset();
    },
    onSuccess: setPlan,
  });
  const enable = useMutation({
    mutationFn: async (serviceName: string) => await enableServiceAndSettle(apiClients, projectId, serviceName),
    onSuccess: () => review.mutate(),
  });

  const edit = (change: () => void) => {
    change();
    setPlan(null);
    review.reset();
    // Inputs are locked while applying, so this clears only a finished run.
    run.reset();
  };

  const apply = () => {
    if (!plan) return;
    const reviewed = plan;
    const entered = values;
    setPlan(null);
    setValues({});
    void run.start({
      plan: reviewed,
      values: entered,
      environment,
      source: source(),
      marker: chosen ? `template-${chosen.templateId}` : "console",
    });
  };

  const choose = (template: Template | null) =>
    edit(() => {
      setChosen(template);
      setParameters({});
      setValues({});
    });

  // Locked while reviewing too: a plan arriving after an edit would be of other input,
  // and the secret values are written before the server compares hashes. Also
  // while an enablement settles, so that nothing runs before the service answers.
  const busy = run.running || review.isPending || enable.isPending;

  const error = review.error
    ? getErrorMessage(review.error, t("manifests.planFailed"))
    : enable.error
      ? getErrorMessage(enable.error, t("manifests.enableFailed"))
      : version.error
        ? getErrorMessage(version.error, t("manifests.templates.failed"))
        : "";

  return (
    <div className="grid gap-4 p-8">
      <PageHeader title={t("manifests.title")} />
      <p className="text-sm text-muted-foreground">{t("manifests.description")}</p>

      <TemplatePanel
        apiClients={apiClients}
        projectId={projectId}
        disabled={busy}
        onUse={choose}
        onDeleted={(templateId) => {
          if (chosen?.templateId === templateId) choose(null);
        }}
      />

      {chosen ? (
        version.data && (
          <TemplateParameters
            name={chosen.name}
            description={chosen.description}
            version={version.data}
            values={parameters}
            disabled={busy}
            onValue={(name, value) => edit(() => setParameters((current) => ({ ...current, [name]: value })))}
            onClose={() => choose(null)}
          />
        )
      ) : (
        <>
          <div className="grid gap-1 text-sm">
            <label htmlFor="manifest-text">{t("manifests.manifest")}</label>
            <Textarea
              id="manifest-text"
              className="font-mono"
              rows={14}
              value={manifest}
              disabled={busy}
              onChange={(e) => edit(() => setManifest(e.target.value))}
            />
          </div>
          <SaveTemplate apiClients={apiClients} projectId={projectId} manifest={manifest} />
        </>
      )}
      <div className="grid max-w-sm gap-1 text-sm">
        <label htmlFor="manifest-environment">{t("manifests.environment")}</label>
        <select
          id="manifest-environment"
          className="rounded border border-input bg-background p-2"
          value={environment}
          disabled={busy}
          onChange={(e) => edit(() => setEnvironment(e.target.value))}
        >
          <option value="">{t("manifests.asWritten")}</option>
          {(environments.data ?? []).map((env) => (
            <option key={env.environmentId} value={env.name}>
              {env.name}
            </option>
          ))}
        </select>
      </div>
      <div>
        <Button onClick={() => review.mutate()} disabled={(chosen ? !version.data : manifest.trim() === "") || busy}>
          {t("manifests.review")}
        </Button>
      </div>

      {review.isPending && <p role="status">{t("manifests.reviewing")}</p>}
      {enable.isPending && <p role="status">{t("services.settling")}</p>}
      {error && (
        <p role="alert" className="text-destructive">
          {error}
        </p>
      )}

      {plan && (
        <>
          {plan.expandedManifest && (
            <div className="grid gap-1 text-sm">
              <p className="font-medium">{t("manifests.templates.expanded")}</p>
              <pre className="overflow-auto rounded border border-border p-3 font-mono">{plan.expandedManifest}</pre>
            </div>
          )}
          <PlanView plan={plan} />
          <PlanRequirements
            plan={plan}
            values={values}
            onValue={(name, value) => setValues((current) => ({ ...current, [name]: value }))}
            onEnable={(service) => enable.mutate(service)}
            enabling={enable.isPending}
          />
          <div>
            <Button onClick={apply} disabled={!canApply(plan, values)}>
              {t("manifests.apply")}
            </Button>
          </div>
        </>
      )}

      <ResultList run={run} />
    </div>
  );
}
