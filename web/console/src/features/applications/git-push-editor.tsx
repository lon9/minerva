import { type ApiClients, type AutoBuildSettings, getErrorMessage } from "@minerva/api-client";
import { useTranslation } from "@minerva/i18n";
import { Button, FormField, Input, Select } from "@minerva/ui";
import { useMutation } from "@tanstack/react-query";
import React, { useState } from "react";
import { useBuildpacksAvailable } from "../../lib/use-buildpacks-available";
import {
  GitCredentialSelect,
  gitUrlPlaceholder,
  useGitHubAppRepository,
} from "../git-credentials/git-credential-select";

const BUILDERS = ["buildpacks", "buildkit"] as const;
const DEFAULT_BUILDER = BUILDERS[0];

export interface AutoBuildValues {
  enabled: boolean;
  url: string;
  builder: string;
  branch: string;
  contextDir: string;
  dockerfilePath: string;
  credentialRef: string;
}

interface GitPushEditorProps {
  apiClients: ApiClients;
  projectId: string;
  environmentId: string;
  applicationId: string;
  current?: AutoBuildSettings;
  disabled: boolean;
  onSave: (autoBuild: AutoBuildValues) => void;
}

interface RotatedSecret {
  secret: string;
  webhookPath: string;
}

// Mirrors the server rule that an enabled setting needs a clone target; the
// server (URL scheme, branch and credential checks) stays the authority.
// A GitHub App credential names its repository, so urlFromCredential lets the URL stay empty.
export function isAutoBuildValid(values: AutoBuildValues, urlFromCredential = false): boolean {
  return !(values.enabled && ((values.url.trim() === "" && !urlFromCredential) || values.branch.trim() === ""));
}

export function GitPushEditor({
  apiClients,
  projectId,
  environmentId,
  applicationId,
  current,
  disabled,
  onSave,
}: GitPushEditorProps): React.ReactElement {
  const { t } = useTranslation();
  const [enabled, setEnabled] = useState(current?.enabled ?? false);
  const [url, setUrl] = useState(current?.url ?? "");
  const [branch, setBranch] = useState(current?.branch ?? "");
  const [chosenBuilder, setBuilder] = useState(current?.builder || DEFAULT_BUILDER);
  const buildpacksAvailable = useBuildpacksAvailable(apiClients, projectId);
  const builder = buildpacksAvailable ? chosenBuilder : "buildkit";
  const [contextDir, setContextDir] = useState(current?.contextDir ?? "");
  const [dockerfilePath, setDockerfilePath] = useState(current?.dockerfilePath ?? "");
  const [credentialRef, setCredentialRef] = useState(current?.credentialRef ?? "");
  const appRepository = useGitHubAppRepository(apiClients, projectId, environmentId, credentialRef.trim());
  const [invalid, setInvalid] = useState(false);
  const [rotated, setRotated] = useState<RotatedSecret | null>(null);
  const [actionError, setActionError] = useState("");

  const rotateMutation = useMutation({
    mutationFn: async () => {
      setActionError("");
      return await apiClients.applicationAdmin.rotateWebhookSecret({ projectId, environmentId, applicationId });
    },
    onSuccess: (response) => setRotated({ secret: response.secret, webhookPath: response.webhookPath }),
    onError: (error) => setActionError(getErrorMessage(error, t("applications.settings.gitPush.rotateFailed"))),
  });

  const values: AutoBuildValues = {
    enabled,
    url: url.trim(),
    builder,
    branch: branch.trim(),
    contextDir: contextDir.trim(),
    // Only BuildKit reads a Dockerfile, and the server refuses a path for any other builder.
    dockerfilePath: builder === "buildkit" ? dockerfilePath.trim() : "",
    credentialRef: credentialRef.trim(),
  };
  const stored: AutoBuildValues = {
    enabled: current?.enabled ?? false,
    url: current?.url ?? "",
    builder: current?.builder || (buildpacksAvailable ? DEFAULT_BUILDER : "buildkit"),
    branch: current?.branch ?? "",
    contextDir: current?.contextDir ?? "",
    dockerfilePath: current?.dockerfilePath ?? "",
    credentialRef: current?.credentialRef ?? "",
  };
  const changed = (Object.keys(values) as (keyof AutoBuildValues)[]).some((key) => values[key] !== stored[key]);

  const handleSave = (): void => {
    const valid = isAutoBuildValid(values, appRepository !== "");
    setInvalid(!valid);
    if (valid) {
      onSave(values);
    }
  };

  const busy = disabled || rotateMutation.isPending;

  return (
    <div className="grid max-w-md gap-4">
      {(invalid || actionError) && (
        <p role="alert" className="text-sm text-destructive">
          {invalid ? t("applications.settings.gitPush.required") : actionError}
        </p>
      )}

      <label className="flex items-center gap-2 text-sm font-medium">
        <input type="checkbox" checked={enabled} onChange={(e) => setEnabled(e.target.checked)} />
        {t("applications.settings.gitPush.enabled")}
      </label>
      <FormField label={t("applications.settings.gitPush.url")}>
        {(controlProps) => (
          <Input
            {...controlProps}
            placeholder={gitUrlPlaceholder(t, appRepository)}
            value={url}
            onChange={(e) => setUrl(e.target.value)}
          />
        )}
      </FormField>
      <FormField label={t("applications.settings.gitPush.branch")}>
        {(controlProps) => <Input {...controlProps} value={branch} onChange={(e) => setBranch(e.target.value)} />}
      </FormField>
      <FormField label={t("applications.settings.gitPush.contextDir")}>
        {(controlProps) => (
          <Input
            {...controlProps}
            placeholder={t("applications.settings.gitPush.contextDirPlaceholder")}
            value={contextDir}
            onChange={(e) => setContextDir(e.target.value)}
          />
        )}
      </FormField>
      {!buildpacksAvailable && <p className="text-sm text-muted-foreground">{t("clusterArch.buildkitOnly")}</p>}
      <FormField label={t("applications.settings.gitPush.builder")}>
        {(controlProps) => (
          <Select
            {...controlProps}
            options={BUILDERS.filter((name) => buildpacksAvailable || name !== "buildpacks").map((name) => ({
              value: name,
              label: name,
            }))}
            value={builder}
            onValueChange={setBuilder}
          />
        )}
      </FormField>
      {builder === "buildkit" && (
        <FormField label={t("applications.settings.gitPush.dockerfilePath")}>
          {(controlProps) => (
            <Input
              {...controlProps}
              placeholder={t("applications.settings.gitPush.dockerfilePathPlaceholder")}
              value={dockerfilePath}
              onChange={(e) => setDockerfilePath(e.target.value)}
            />
          )}
        </FormField>
      )}
      <GitCredentialSelect
        apiClients={apiClients}
        projectId={projectId}
        environmentId={environmentId}
        label={t("applications.settings.gitPush.credential")}
        value={credentialRef}
        onChange={setCredentialRef}
      />
      <div>
        <Button disabled={busy || !changed} onClick={handleSave}>
          {t("applications.settings.gitPush.save")}
        </Button>
      </div>

      <div className="grid gap-3 border-t border-border pt-4">
        <p className="text-sm text-muted-foreground">{t("applications.settings.gitPush.webhookHelp")}</p>
        <div>
          <Button variant="outline" size="sm" disabled={busy} onClick={() => rotateMutation.mutate()}>
            {t("applications.settings.gitPush.rotate")}
          </Button>
        </div>
        {rotated && (
          <div className="grid gap-1 text-sm">
            <p>{t("applications.settings.gitPush.secretOnce")}</p>
            <p>
              {t("applications.settings.gitPush.secret")}: <code>{rotated.secret}</code>
            </p>
            <p>
              {t("applications.settings.gitPush.webhookPath")}: <code>{rotated.webhookPath}</code>
            </p>
          </div>
        )}
      </div>
    </div>
  );
}
