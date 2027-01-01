import { type ApiClients, type GitCredential, GitCredentialType, getErrorMessage } from "@minerva/api-client";
import { useTranslation } from "@minerva/i18n";
import { FormField, Select } from "@minerva/ui";
import { useQuery } from "@tanstack/react-query";
import React from "react";
import { useCredentialTypeLabel } from "./credential-type";

type Translate = ReturnType<typeof useTranslation>["t"];

interface GitCredentialSelectProps {
  apiClients: ApiClients;
  projectId: string;
  environmentId: string;
  label: string;
  value: string;
  onChange: (gitCredentialId: string) => void;
}

// A select item cannot carry an empty value, so "no credential" gets a sentinel.
const NO_CREDENTIAL = "__none__";

function useGitCredentials(apiClients: ApiClients, projectId: string, environmentId: string) {
  return useQuery({
    queryKey: ["git-credentials", projectId, environmentId],
    queryFn: async () => await apiClients.gitCredentialAdmin.listGitCredentials({ projectId, environmentId }),
    enabled: projectId !== "" && environmentId !== "",
  });
}

/**
 * The "owner/name" repository a GitHub App credential selects, or "" when the id is
 * empty, unknown or another credential type. A GitHub App credential already names
 * its repository, so a form can leave the Git URL empty and the server fills it in.
 */
export function useGitHubAppRepository(
  apiClients: ApiClients,
  projectId: string,
  environmentId: string,
  gitCredentialId: string,
): string {
  const credentials = useGitCredentials(apiClients, projectId, environmentId).data?.gitCredentials ?? [];
  const selected = credentials.find((gc: GitCredential) => gc.gitCredentialId === gitCredentialId);
  return selected?.type === GitCredentialType.GITHUB_APP ? (selected.githubRepository?.repositoryFullName ?? "") : "";
}

/** Placeholder of a Git URL field that a GitHub App credential makes optional. */
export function gitUrlPlaceholder(t: Translate, appRepository: string): string | undefined {
  return appRepository === ""
    ? undefined
    : t("gitCredentials.select.takenFromCredential", { repository: appRepository });
}

/**
 * Picks the Git credential a Build clones with, from the Environment's registered
 * credentials. An empty value means a public repository. A value that is not in
 * the list (still loading, or deleted since) stays selectable so saving a form
 * never silently drops it.
 */
export function GitCredentialSelect({
  apiClients,
  projectId,
  environmentId,
  label,
  value,
  onChange,
}: GitCredentialSelectProps): React.ReactElement {
  const { t } = useTranslation();
  const typeLabel = useCredentialTypeLabel();
  const query = useGitCredentials(apiClients, projectId, environmentId);
  const credentials = query.data?.gitCredentials ?? [];
  const known = credentials.some((gc: GitCredential) => gc.gitCredentialId === value);

  /** What a credential is called in a picker: its name, and the repository or host it is for. */
  const describe = (gc: GitCredential): string =>
    t("gitCredentials.select.describe", {
      name: gc.displayName,
      type: typeLabel(gc.type),
      target: gc.githubRepository?.repositoryFullName || gc.host,
    });

  return (
    <FormField
      label={label}
      error={query.error ? getErrorMessage(query.error, t("gitCredentials.select.loadFailed")) : undefined}
    >
      {(controlProps) => (
        <Select
          {...controlProps}
          options={[
            { value: NO_CREDENTIAL, label: t("gitCredentials.select.none") },
            ...(value !== "" && !known ? [{ value, label: value }] : []),
            ...credentials.map((gc: GitCredential) => ({ value: gc.gitCredentialId, label: describe(gc) })),
          ]}
          value={value === "" ? NO_CREDENTIAL : value}
          onValueChange={(next) => onChange(next === NO_CREDENTIAL ? "" : next)}
        />
      )}
    </FormField>
  );
}
