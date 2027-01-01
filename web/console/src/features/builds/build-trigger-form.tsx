import { type ApiClients, type Application, Builder, getErrorMessage } from "@minerva/api-client";
import { useTranslation } from "@minerva/i18n";
import { Button, FormField, Input, Select } from "@minerva/ui";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import React, { useState } from "react";
import { useBuildpacksAvailable } from "../../lib/use-buildpacks-available";
import {
  GitCredentialSelect,
  gitUrlPlaceholder,
  useGitHubAppRepository,
} from "../git-credentials/git-credential-select";

interface BuildTriggerFormProps {
  apiClients: ApiClients;
  projectId: string;
  environmentId: string;
  applications: readonly Application[];
  onTriggered: () => void;
}

type SourceKind = "git" | "image";

// A select item cannot carry an empty value, so "no application" gets a sentinel.
const NO_APPLICATION = "__none__";

export function BuildTriggerForm({
  apiClients,
  projectId,
  environmentId,
  applications,
  onTriggered,
}: BuildTriggerFormProps): React.ReactElement {
  const { t } = useTranslation();
  const [sourceKind, setSourceKind] = useState<SourceKind>("git");
  const [gitUrl, setGitUrl] = useState("");
  const [gitRef, setGitRef] = useState("");
  const [contextDir, setContextDir] = useState("");
  const [dockerfilePath, setDockerfilePath] = useState("");
  const [credentialRef, setCredentialRef] = useState("");
  const [image, setImage] = useState("");
  const [chosenBuilder, setBuilder] = useState<Builder>(Builder.BUILDPACKS);
  const buildpacksAvailable = useBuildpacksAvailable(apiClients, projectId);
  const builder = buildpacksAvailable ? chosenBuilder : Builder.BUILDKIT;
  const [applicationId, setApplicationId] = useState("");
  const [destinationRepository, setDestinationRepository] = useState("");
  const [error, setError] = useState("");
  const queryClient = useQueryClient();

  const isImage = sourceKind === "image";
  // Only BuildKit reads a Dockerfile, and the server refuses a path for any other builder.
  const sendDockerfilePath = builder === Builder.BUILDKIT ? dockerfilePath.trim() : "";
  // A GitHub App credential names its repository, so the URL may stay empty.
  const appRepository = useGitHubAppRepository(apiClients, projectId, environmentId, credentialRef);
  const sourceFilled = isImage ? image !== "" : gitUrl !== "" || appRepository !== "";

  const triggerMutation = useMutation({
    mutationFn: async () => {
      setError("");
      return await apiClients.buildAdmin.triggerBuild({
        projectId,
        environmentId,
        applicationId,
        destinationRepository,
        // An existing image skips the build, so the server requires no builder.
        builder: isImage ? Builder.UNSPECIFIED : builder,
        source: isImage
          ? { source: { case: "existingImage", value: image } }
          : {
              source: {
                case: "git",
                value: {
                  url: gitUrl,
                  ref: gitRef,
                  contextDir: contextDir.trim(),
                  dockerfilePath: sendDockerfilePath,
                  credentialRef,
                },
              },
            },
      });
    },
    onSuccess: async () => {
      await queryClient.invalidateQueries({ queryKey: ["builds"] });
      onTriggered();
    },
    onError: (err: unknown) => setError(getErrorMessage(err, t("builds.triggerFailed"))),
  });

  return (
    <form
      className="grid gap-4"
      aria-label={t("builds.trigger")}
      onSubmit={(event) => {
        event.preventDefault();
        triggerMutation.mutate();
      }}
    >
      {error && (
        <p role="alert" className="text-sm text-destructive">
          {error}
        </p>
      )}

      <FormField label={t("builds.form.source")}>
        {(controlProps) => (
          <Select
            {...controlProps}
            options={[
              { value: "git", label: t("builds.form.sourceGit") },
              { value: "image", label: t("builds.form.sourceImage") },
            ]}
            value={sourceKind}
            onValueChange={(next) => setSourceKind(next as SourceKind)}
          />
        )}
      </FormField>

      {isImage ? (
        <FormField label={t("builds.form.image")}>
          {(controlProps) => (
            <Input {...controlProps} value={image} onChange={(e) => setImage(e.target.value)} autoComplete="off" />
          )}
        </FormField>
      ) : (
        <>
          <FormField label={t("builds.form.gitUrl")}>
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
          <FormField label={t("builds.form.gitRef")}>
            {(controlProps) => (
              <Input
                {...controlProps}
                placeholder={t("builds.form.gitRefPlaceholder")}
                value={gitRef}
                onChange={(e) => setGitRef(e.target.value)}
                autoComplete="off"
              />
            )}
          </FormField>
          <FormField label={t("builds.form.contextDir")}>
            {(controlProps) => (
              <Input
                {...controlProps}
                placeholder={t("builds.form.contextDirPlaceholder")}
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
            label={t("builds.form.credential")}
            value={credentialRef}
            onChange={setCredentialRef}
          />
          {!buildpacksAvailable && <p className="text-sm text-muted-foreground">{t("clusterArch.buildkitOnly")}</p>}
          <FormField label={t("builds.form.builder")}>
            {(controlProps) => (
              <Select
                {...controlProps}
                options={[
                  ...(buildpacksAvailable
                    ? [{ value: String(Builder.BUILDPACKS), label: t("builds.form.builderBuildpacks") }]
                    : []),
                  { value: String(Builder.BUILDKIT), label: t("builds.form.builderBuildkit") },
                ]}
                value={String(builder)}
                onValueChange={(next) => setBuilder(Number(next))}
              />
            )}
          </FormField>
          {builder === Builder.BUILDKIT && (
            <FormField label={t("builds.form.dockerfilePath")}>
              {(controlProps) => (
                <Input
                  {...controlProps}
                  placeholder={t("builds.form.dockerfilePathPlaceholder")}
                  value={dockerfilePath}
                  onChange={(e) => setDockerfilePath(e.target.value)}
                  autoComplete="off"
                />
              )}
            </FormField>
          )}
        </>
      )}

      <FormField label={t("builds.form.application")}>
        {(controlProps) => (
          <Select
            {...controlProps}
            options={[
              { value: NO_APPLICATION, label: t("builds.form.applicationNone") },
              ...applications.map((app) => ({ value: app.applicationId, label: app.displayName })),
            ]}
            value={applicationId === "" ? NO_APPLICATION : applicationId}
            onValueChange={(next) => setApplicationId(next === NO_APPLICATION ? "" : next)}
          />
        )}
      </FormField>

      <FormField label={t("builds.form.destination")}>
        {(controlProps) => (
          <Input
            {...controlProps}
            placeholder={t("builds.form.destinationPlaceholder")}
            value={destinationRepository}
            onChange={(e) => setDestinationRepository(e.target.value)}
            autoComplete="off"
          />
        )}
      </FormField>

      <div className="flex justify-end">
        <Button type="submit" disabled={!sourceFilled || triggerMutation.isPending}>
          {t("builds.form.submit")}
        </Button>
      </div>
    </form>
  );
}
