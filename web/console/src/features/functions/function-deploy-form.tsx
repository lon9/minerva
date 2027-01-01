import { type ApiClients, getErrorMessage } from "@minerva/api-client";
import { useTranslation } from "@minerva/i18n";
import { Button, FormField, Input, Select, Textarea } from "@minerva/ui";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import React, { useState } from "react";
import { useBuildpacksAvailable } from "../../lib/use-buildpacks-available";
import { ConfigRevisionSelect } from "../configs/config-revision-select";
import { parseEnvText } from "../configs/env-text";
import {
  GitCredentialSelect,
  gitUrlPlaceholder,
  useGitHubAppRepository,
} from "../git-credentials/git-credential-select";
import { FunctionBuildProgress } from "./function-build-progress";

interface FunctionDeployFormProps {
  apiClients: ApiClients;
  projectId: string;
  environmentId: string;
  functionId: string;
}

type SourceKind = "git" | "image";

const RUNTIMES = [
  { value: "nodejs", label: "Node.js" },
  { value: "python", label: "Python" },
  { value: "go", label: "Go" },
] as const;

export function FunctionDeployForm({
  apiClients,
  projectId,
  environmentId,
  functionId,
}: FunctionDeployFormProps): React.ReactElement {
  const { t } = useTranslation();
  const [chosenSourceKind, setSourceKind] = useState<SourceKind>("git");
  // A git source is built with Buildpacks.
  const buildpacksAvailable = useBuildpacksAvailable(apiClients, projectId);
  const sourceKind: SourceKind = buildpacksAvailable ? chosenSourceKind : "image";
  const [gitUrl, setGitUrl] = useState("");
  const [gitRef, setGitRef] = useState("");
  const [contextDir, setContextDir] = useState("");
  const [credentialRef, setCredentialRef] = useState("");
  const [image, setImage] = useState("");
  const [entryPoint, setEntryPoint] = useState("");
  const [runtime, setRuntime] = useState("nodejs");
  const [error, setError] = useState("");
  const [buildId, setBuildId] = useState("");
  const [envText, setEnvText] = useState("");
  const [configRef, setConfigRef] = useState("");
  const queryClient = useQueryClient();

  const isImage = sourceKind === "image";
  // A git source is built with the Functions Framework, which needs the entry point.
  // A GitHub App credential names its repository, so the URL may stay empty.
  const appRepository = useGitHubAppRepository(apiClients, projectId, environmentId, credentialRef);
  const canDeploy = isImage ? image !== "" : (gitUrl !== "" || appRepository !== "") && entryPoint !== "";

  const deployMutation = useMutation({
    mutationFn: async () => {
      setError("");
      setBuildId("");
      const parsedEnv = parseEnvText(envText, t);
      if (!parsedEnv.ok) throw new Error(t("functions.deploy.envVarsInvalid", { error: parsedEnv.error }));
      return await apiClients.functionAdmin.deployFunction({
        projectId,
        environmentId,
        functionId,
        // An existing image skips the build, so neither entry point nor runtime applies.
        entryPoint: isImage ? "" : entryPoint,
        runtime: isImage ? "" : runtime,
        container: { env: parsedEnv.pairs },
        configRef,
        source: isImage
          ? { source: { case: "existingImage", value: image } }
          : {
              source: {
                case: "git",
                value: { url: gitUrl, ref: gitRef, contextDir: contextDir.trim(), credentialRef },
              },
            },
      });
    },
    onSuccess: async (response) => {
      setBuildId(response.buildId);
      await queryClient.invalidateQueries({ queryKey: ["function-versions", projectId, environmentId, functionId] });
    },
    onError: (err: unknown) => setError(getErrorMessage(err, t("functions.deploy.failed"))),
  });

  return (
    <form
      className="grid max-w-xl gap-4"
      aria-label={t("functions.deploy.title")}
      onSubmit={(event) => {
        event.preventDefault();
        deployMutation.mutate();
      }}
    >
      {error && (
        <p role="alert" className="text-sm text-destructive">
          {error}
        </p>
      )}
      {buildId && (
        <FunctionBuildProgress
          key={buildId}
          apiClients={apiClients}
          projectId={projectId}
          environmentId={environmentId}
          functionId={functionId}
          buildId={buildId}
        />
      )}

      {!buildpacksAvailable && <p className="text-sm text-muted-foreground">{t("clusterArch.functionImageOnly")}</p>}
      <FormField label={t("functions.deploy.source")}>
        {(controlProps) => (
          <Select
            {...controlProps}
            options={[
              ...(buildpacksAvailable ? [{ value: "git", label: t("functions.deploy.sourceGit") }] : []),
              { value: "image", label: t("functions.deploy.sourceImage") },
            ]}
            value={sourceKind}
            onValueChange={(next) => setSourceKind(next as SourceKind)}
          />
        )}
      </FormField>

      {isImage ? (
        <FormField label={t("functions.deploy.image")}>
          {(controlProps) => (
            <Input {...controlProps} value={image} onChange={(e) => setImage(e.target.value)} autoComplete="off" />
          )}
        </FormField>
      ) : (
        <>
          <FormField label={t("functions.deploy.gitUrl")}>
            {(controlProps) => (
              <Input
                {...controlProps}
                placeholder={gitUrlPlaceholder(t, appRepository)}
                value={gitUrl}
                onChange={(e) => setGitUrl(e.target.value)}
                autoComplete="off"
              />
            )}
          </FormField>
          <FormField label={t("functions.deploy.gitRef")}>
            {(controlProps) => (
              <Input
                {...controlProps}
                placeholder={t("functions.deploy.gitRefPlaceholder")}
                value={gitRef}
                onChange={(e) => setGitRef(e.target.value)}
                autoComplete="off"
              />
            )}
          </FormField>
          <FormField label={t("functions.deploy.contextDir")}>
            {(controlProps) => (
              <Input
                {...controlProps}
                placeholder={t("functions.deploy.contextDirPlaceholder")}
                value={contextDir}
                onChange={(e) => setContextDir(e.target.value)}
                autoComplete="off"
              />
            )}
          </FormField>
          <GitCredentialSelect
            apiClients={apiClients}
            projectId={projectId}
            environmentId={environmentId}
            label={t("functions.deploy.credential")}
            value={credentialRef}
            onChange={setCredentialRef}
          />
          <FormField label={t("functions.deploy.entryPoint")}>
            {(controlProps) => (
              <Input
                {...controlProps}
                placeholder={t("functions.deploy.entryPointPlaceholder")}
                value={entryPoint}
                onChange={(e) => setEntryPoint(e.target.value)}
                autoComplete="off"
              />
            )}
          </FormField>
          <FormField label={t("functions.deploy.runtime")}>
            {(controlProps) => (
              <Select {...controlProps} options={RUNTIMES} value={runtime} onValueChange={setRuntime} />
            )}
          </FormField>
        </>
      )}

      <FormField label={t("functions.deploy.envVars")}>
        {(controlProps) => (
          <Textarea
            {...controlProps}
            rows={3}
            className="font-mono"
            placeholder={t("functions.deploy.envVarsPlaceholder")}
            value={envText}
            onChange={(e) => setEnvText(e.target.value)}
          />
        )}
      </FormField>
      <ConfigRevisionSelect
        apiClients={apiClients}
        projectId={projectId}
        environmentId={environmentId}
        label={t("functions.deploy.config")}
        value={configRef}
        onChange={setConfigRef}
      />

      <div>
        <Button type="submit" disabled={!canDeploy || deployMutation.isPending}>
          {t("functions.deploy.submit")}
        </Button>
      </div>
    </form>
  );
}
