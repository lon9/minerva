import { type ApiClients, getErrorMessage, RolloutType } from "@minerva/api-client";
import { currentLocale, formatDateTime, useTranslation } from "@minerva/i18n";
import { timestampToDate } from "@minerva/shell";
import { Button, FormField, Input, Select, Textarea } from "@minerva/ui";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import React, { useState } from "react";
import { isAvailable } from "../../lib/resource-status";
import { shortId } from "../../lib/short-id";
import { ConfigRevisionSelect } from "../configs/config-revision-select";
import { parseEnvText } from "../configs/env-text";

const SHORT_COMMIT_LENGTH = 7;

interface ReleaseCreateFormProps {
  apiClients: ApiClients;
  projectId: string;
  environmentId: string;
  applicationId: string;
  onCreated: () => void;
}

// "10, 50, 100" -> [{ weight: 10 }, ...]; blanks are dropped, anything else
// is left for the server to validate (range, ordering).
function parseCanarySteps(text: string): { weight: number }[] {
  return text
    .split(",")
    .map((part) => part.trim())
    .filter((part) => part !== "")
    .map((part) => ({ weight: Number(part) }));
}

export function ReleaseCreateForm({
  apiClients,
  projectId,
  environmentId,
  applicationId,
  onCreated,
}: ReleaseCreateFormProps): React.ReactElement {
  const { t } = useTranslation();
  const [buildId, setBuildId] = useState("");
  const [port, setPort] = useState("");
  const [strategy, setStrategy] = useState<RolloutType>(RolloutType.ROLLING_UPDATE);
  const [canaryText, setCanaryText] = useState("");
  const [envText, setEnvText] = useState("");
  const [configRef, setConfigRef] = useState("");
  const [error, setError] = useState("");
  const queryClient = useQueryClient();

  const { data: buildsData } = useQuery({
    queryKey: ["builds", projectId, environmentId, applicationId],
    queryFn: async () => await apiClients.buildAdmin.listBuilds({ projectId, environmentId, applicationId }),
  });
  // Newest first: the build someone just made is the one they usually release.
  const succeededBuilds = (buildsData?.builds ?? [])
    .filter((build) => isAvailable(build.status))
    .sort(
      (a, b) =>
        Number((b.startTime ?? b.createTime)?.seconds ?? 0) - Number((a.startTime ?? a.createTime)?.seconds ?? 0),
    );
  const buildLabel = (build: (typeof succeededBuilds)[number]): string => {
    const started = build.startTime ?? build.createTime;
    return t("releases.form.buildOption", {
      commit: build.resolvedCommit.slice(0, SHORT_COMMIT_LENGTH) || "—",
      time: started === undefined ? "—" : formatDateTime(timestampToDate(started), currentLocale()),
      id: shortId(build.buildId),
    });
  };

  const isCanary = strategy === RolloutType.CANARY;

  const createMutation = useMutation({
    mutationFn: async () => {
      setError("");
      const parsedEnv = parseEnvText(envText, t);
      if (!parsedEnv.ok) throw new Error(t("releases.form.envVarsInvalid", { error: parsedEnv.error }));
      return await apiClients.releaseAdmin.createRelease({
        projectId,
        environmentId,
        applicationId,
        buildId,
        // The port is required for a web Application; a worker may omit it or declare an internal TCP port (ADR-0177).
        container: { ...(port === "" ? {} : { port: Number(port) }), env: parsedEnv.pairs },
        configRef,
        rolloutStrategy: { type: strategy, canarySteps: isCanary ? parseCanarySteps(canaryText) : [] },
      });
    },
    onSuccess: async () => {
      await queryClient.invalidateQueries({ queryKey: ["releases"] });
      onCreated();
    },
    onError: (err: unknown) => setError(getErrorMessage(err, t("releases.createFailed"))),
  });

  return (
    <form
      className="grid gap-4"
      aria-label={t("releases.create")}
      onSubmit={(event) => {
        event.preventDefault();
        createMutation.mutate();
      }}
    >
      {error && (
        <p role="alert" className="text-sm text-destructive">
          {error}
        </p>
      )}

      <FormField label={t("releases.form.build")}>
        {(controlProps) => (
          <Select
            {...controlProps}
            placeholder={t("releases.form.buildPlaceholder")}
            options={succeededBuilds.map((build) => ({
              value: build.buildId,
              label: buildLabel(build),
            }))}
            value={buildId}
            onValueChange={setBuildId}
          />
        )}
      </FormField>

      <FormField label={t("releases.form.port")}>
        {(controlProps) => (
          <Input
            {...controlProps}
            type="number"
            min={1}
            max={65535}
            placeholder={t("releases.form.portPlaceholder")}
            value={port}
            onChange={(e) => setPort(e.target.value)}
          />
        )}
      </FormField>

      <FormField label={t("releases.form.envVars")}>
        {(controlProps) => (
          <Textarea
            {...controlProps}
            rows={3}
            className="font-mono"
            placeholder={t("releases.form.envVarsPlaceholder")}
            value={envText}
            onChange={(e) => setEnvText(e.target.value)}
          />
        )}
      </FormField>

      <ConfigRevisionSelect
        apiClients={apiClients}
        projectId={projectId}
        environmentId={environmentId}
        label={t("releases.form.config")}
        value={configRef}
        onChange={setConfigRef}
      />

      <FormField label={t("releases.form.strategy")}>
        {(controlProps) => (
          <Select
            {...controlProps}
            options={[
              { value: String(RolloutType.ROLLING_UPDATE), label: t("releases.strategy.rollingUpdate") },
              { value: String(RolloutType.CANARY), label: t("releases.strategy.canary") },
            ]}
            value={String(strategy)}
            onValueChange={(next) => setStrategy(Number(next))}
          />
        )}
      </FormField>

      {isCanary && (
        <FormField label={t("releases.form.canarySteps")}>
          {(controlProps) => (
            <Input
              {...controlProps}
              placeholder={t("releases.form.canaryStepsPlaceholder")}
              value={canaryText}
              onChange={(e) => setCanaryText(e.target.value)}
              autoComplete="off"
            />
          )}
        </FormField>
      )}

      <div className="flex justify-end">
        <Button type="submit" disabled={!buildId || createMutation.isPending}>
          {t("releases.form.submit")}
        </Button>
      </div>
    </form>
  );
}
