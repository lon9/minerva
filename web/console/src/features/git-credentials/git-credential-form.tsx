import {
  type ApiClients,
  GitCredentialType,
  type GitHubInstallation,
  GitHubInstallationState,
  type GitHubRepository,
  getErrorMessage,
} from "@minerva/api-client";
import { useTranslation } from "@minerva/i18n";
import { Button, FormField, Input, Select, Textarea } from "@minerva/ui";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import React, { useState } from "react";

interface GitCredentialFormProps {
  apiClients: ApiClients;
  projectId: string;
  environmentId: string;
  onRegistered: () => void;
}

const DEFAULT_HTTPS_USERNAME = "x-access-token";

// secretFor builds only the fields of the chosen type, so a value typed for the
// other type earlier is never sent.
function secretFor(type: GitCredentialType, fields: { token: string; sshKey: string; knownHosts: string }) {
  if (type === GitCredentialType.SSH_KEY) {
    return { sshPrivateKey: fields.sshKey, knownHosts: fields.knownHosts };
  }
  return { username: DEFAULT_HTTPS_USERNAME, token: fields.token };
}

export function GitCredentialForm({
  apiClients,
  projectId,
  environmentId,
  onRegistered,
}: GitCredentialFormProps): React.ReactElement {
  const { t } = useTranslation();
  const [name, setName] = useState("");
  const [type, setType] = useState<GitCredentialType>(GitCredentialType.HTTPS_TOKEN);
  const [host, setHost] = useState("");
  const [token, setToken] = useState("");
  const [sshKey, setSshKey] = useState("");
  const [knownHosts, setKnownHosts] = useState("");
  const [installationId, setInstallationId] = useState("");
  const [repositoryId, setRepositoryId] = useState("");
  const [error, setError] = useState("");
  const queryClient = useQueryClient();

  const isSsh = type === GitCredentialType.SSH_KEY;
  const isGitHubApp = type === GitCredentialType.GITHUB_APP;

  // Only an installation GitHub still reports as active can list or mint anything.
  const installationsQuery = useQuery({
    queryKey: ["github-installations", projectId],
    queryFn: async () => await apiClients.githubAppAdmin.listGitHubInstallations({ projectId }),
    enabled: isGitHubApp && projectId !== "",
    retry: false,
  });
  const installations = (installationsQuery.data?.installations ?? []).filter(
    (i: GitHubInstallation) => i.state === GitHubInstallationState.ACTIVE,
  );
  const repositoriesQuery = useQuery({
    queryKey: ["github-repositories", projectId, installationId],
    queryFn: async () =>
      await apiClients.githubAppAdmin.listGitHubRepositories({
        projectId,
        githubInstallationId: BigInt(installationId),
      }),
    enabled: isGitHubApp && installationId !== "",
    retry: false,
  });
  const repositories = repositoriesQuery.data?.repositories ?? [];
  const selectedRepository = repositories.find((r: GitHubRepository) => String(r.repositoryId) === repositoryId);

  const secretFilled = isSsh ? sshKey !== "" && knownHosts !== "" : token !== "";
  const canSubmit = isGitHubApp
    ? name !== "" && installationId !== "" && repositoryId !== ""
    : name !== "" && host !== "" && secretFilled;

  const createMutation = useMutation({
    mutationFn: async () => {
      setError("");
      if (isGitHubApp) {
        // No host and no secret: the server mints a read-only token for this one repository at build time.
        return await apiClients.gitCredentialAdmin.createGitCredential({
          projectId,
          environmentId,
          displayName: name,
          type,
          githubRepository: { githubInstallationId: BigInt(installationId), repositoryId: BigInt(repositoryId) },
        });
      }
      return await apiClients.gitCredentialAdmin.createGitCredential({
        projectId,
        environmentId,
        displayName: name,
        type,
        host,
        secret: secretFor(type, { token, sshKey, knownHosts }),
      });
    },
    onSuccess: async () => {
      await queryClient.invalidateQueries({ queryKey: ["git-credentials"] });
      onRegistered();
    },
    onError: (err: unknown) => setError(getErrorMessage(err, t("gitCredentials.registerFailed"))),
  });

  return (
    <form
      className="grid gap-4"
      autoComplete="off"
      aria-label={t("gitCredentials.register")}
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

      <FormField label={t("gitCredentials.form.name")}>
        {(controlProps) => (
          <Input {...controlProps} value={name} onChange={(e) => setName(e.target.value)} autoComplete="off" />
        )}
      </FormField>

      <FormField label={t("gitCredentials.form.type")}>
        {(controlProps) => (
          <Select
            {...controlProps}
            options={[
              { value: String(GitCredentialType.HTTPS_TOKEN), label: t("gitCredentials.form.typeHttps") },
              { value: String(GitCredentialType.SSH_KEY), label: t("gitCredentials.form.typeSsh") },
              { value: String(GitCredentialType.GITHUB_APP), label: t("gitCredentials.form.typeGithubApp") },
            ]}
            value={String(type)}
            onValueChange={(next) => setType(Number(next))}
          />
        )}
      </FormField>

      {isGitHubApp ? (
        <>
          <FormField
            label={t("gitCredentials.form.installation")}
            hint={
              installationsQuery.data && installations.length === 0
                ? t("gitCredentials.form.noInstallation")
                : undefined
            }
          >
            {(controlProps) => (
              <Select
                {...controlProps}
                placeholder={t("gitCredentials.form.installationPlaceholder")}
                options={installations.map((i: GitHubInstallation) => ({
                  value: String(i.githubInstallationId),
                  label: i.accountLogin,
                }))}
                value={installationId}
                onValueChange={(next) => {
                  setInstallationId(next);
                  setRepositoryId("");
                }}
              />
            )}
          </FormField>
          <FormField
            label={t("gitCredentials.form.repository")}
            error={
              repositoriesQuery.error
                ? getErrorMessage(repositoriesQuery.error, t("gitCredentials.form.repositoriesFailed"))
                : undefined
            }
            hint={t("gitCredentials.form.githubAppHint", {
              repository: selectedRepository?.fullName ?? t("gitCredentials.form.thisRepository"),
            })}
          >
            {(controlProps) => (
              <Select
                {...controlProps}
                placeholder={t("gitCredentials.form.repositoryPlaceholder")}
                disabled={installationId === ""}
                options={repositories.map((r: GitHubRepository) => ({
                  value: String(r.repositoryId),
                  label: r.fullName,
                }))}
                value={repositoryId}
                onValueChange={setRepositoryId}
              />
            )}
          </FormField>
        </>
      ) : (
        <>
          <FormField label={t("gitCredentials.form.host")} hint={t("gitCredentials.form.hostHint")}>
            {(controlProps) => (
              <Input
                {...controlProps}
                placeholder="github.com"
                value={host}
                onChange={(e) => setHost(e.target.value)}
                autoComplete="off"
              />
            )}
          </FormField>

          {isSsh ? (
            <>
              <FormField label={t("gitCredentials.form.sshKey")}>
                {(controlProps) => (
                  <Textarea
                    {...controlProps}
                    rows={4}
                    className="font-mono text-xs"
                    spellCheck={false}
                    value={sshKey}
                    onChange={(e) => setSshKey(e.target.value)}
                  />
                )}
              </FormField>
              <FormField label={t("gitCredentials.form.knownHosts")}>
                {(controlProps) => (
                  <Textarea
                    {...controlProps}
                    rows={2}
                    className="font-mono text-xs"
                    spellCheck={false}
                    placeholder="git.example.com ssh-ed25519 AAAA..."
                    value={knownHosts}
                    onChange={(e) => setKnownHosts(e.target.value)}
                  />
                )}
              </FormField>
            </>
          ) : (
            <FormField label={t("gitCredentials.form.token")}>
              {(controlProps) => (
                <Input
                  {...controlProps}
                  type="password"
                  autoComplete="new-password"
                  value={token}
                  onChange={(e) => setToken(e.target.value)}
                />
              )}
            </FormField>
          )}
          <p className="text-xs text-muted-foreground">{t("gitCredentials.form.secretHint")}</p>
        </>
      )}

      <div className="flex justify-end">
        <Button type="submit" disabled={!canSubmit || createMutation.isPending}>
          {t("gitCredentials.form.submit")}
        </Button>
      </div>
    </form>
  );
}
