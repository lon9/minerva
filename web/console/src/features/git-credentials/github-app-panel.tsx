import {
  type ApiClients,
  type GitHubInstallation,
  GitHubInstallationState,
  getErrorMessage,
} from "@minerva/api-client";
import { useTranslation } from "@minerva/i18n";
import { Button, ConfirmDialog, StatusBadge, type StatusTone, useToast } from "@minerva/ui";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import React, { useState } from "react";

interface GitHubAppPanelProps {
  apiClients: ApiClients;
  projectId: string;
}

/** Where the callback page links back to: the Git Credentials page the install started from. */
export const GITHUB_APP_RETURN_KEY = "minerva.githubAppReturnTo";

const STATES: Record<number, { key: string; tone: StatusTone }> = {
  [GitHubInstallationState.ACTIVE]: { key: "active", tone: "success" },
  [GitHubInstallationState.SUSPENDED]: { key: "suspended", tone: "warning" },
  [GitHubInstallationState.DELETED]: { key: "uninstalled", tone: "neutral" },
};

function rememberReturnPath(): void {
  try {
    window.sessionStorage.setItem(GITHUB_APP_RETURN_KEY, window.location.pathname);
  } catch {
    // The callback links back to the console root.
  }
}

export function GitHubAppPanel({ apiClients, projectId }: GitHubAppPanelProps): React.ReactElement {
  const { t } = useTranslation();
  const { toast } = useToast();
  const [installationToUnlink, setInstallationToUnlink] = useState<GitHubInstallation | null>(null);
  const queryClient = useQueryClient();

  const listQuery = useQuery({
    queryKey: ["github-installations", projectId],
    queryFn: async () => await apiClients.githubAppAdmin.listGitHubInstallations({ projectId }),
    enabled: projectId !== "",
    // A deployment without a GitHub App answers FAILED_PRECONDITION; the panel then
    // explains it instead of retrying.
    retry: false,
  });
  const installations = listQuery.data?.installations ?? [];

  const connectMutation = useMutation({
    mutationFn: async () => {
      const { installUrl } = await apiClients.githubAppAdmin.getGitHubInstallUrl({ projectId });
      rememberReturnPath();
      window.location.assign(installUrl);
    },
    onError: (error) =>
      toast({ title: getErrorMessage(error, t("gitCredentials.githubApp.connectFailed")), variant: "destructive" }),
  });

  const unlinkMutation = useMutation({
    mutationFn: async (installationId: bigint) =>
      await apiClients.githubAppAdmin.deleteGitHubInstallation({ projectId, githubInstallationId: installationId }),
    onSuccess: () => {
      setInstallationToUnlink(null);
      toast({ title: t("gitCredentials.githubApp.unlinked") });
      void queryClient.invalidateQueries({ queryKey: ["github-installations"] });
    },
    // A GitHub App credential still using the installation makes the server refuse; its message says so.
    onError: (error) => {
      setInstallationToUnlink(null);
      toast({ title: getErrorMessage(error, t("gitCredentials.githubApp.unlinkFailed")), variant: "destructive" });
    },
  });

  return (
    <section className="mb-8 max-w-3xl" aria-labelledby="github-app-heading">
      <div className="mb-2 flex flex-wrap items-center justify-between gap-3">
        <h2 id="github-app-heading" className="text-lg font-semibold">
          {t("gitCredentials.githubApp.title")}
        </h2>
        <Button variant="outline" onClick={() => connectMutation.mutate()} disabled={connectMutation.isPending}>
          {t("gitCredentials.githubApp.connect")}
        </Button>
      </div>
      <p className="mb-3 text-sm text-muted-foreground">{t("gitCredentials.githubApp.description")}</p>

      {listQuery.error && (
        <p role="status" className="mb-3 rounded-md border border-border bg-muted p-3 text-sm">
          {getErrorMessage(listQuery.error, t("gitCredentials.githubApp.unavailable"))}
        </p>
      )}

      <ul className="space-y-2">
        {installations.map((installation: GitHubInstallation) => {
          const state = STATES[installation.state];
          return (
            <li
              key={String(installation.githubInstallationId)}
              className="flex items-center justify-between gap-4 rounded-md border border-border p-3"
            >
              <span className="flex flex-wrap items-center gap-2">
                <strong>{installation.accountLogin}</strong>
                <span className="text-sm text-muted-foreground">
                  (
                  {t("gitCredentials.githubApp.accountSummary", {
                    type: installation.accountType,
                    selection:
                      installation.repositorySelection === "all"
                        ? t("gitCredentials.githubApp.selectionAll")
                        : t("gitCredentials.githubApp.selectionSelected"),
                  })}
                  )
                </span>
                <StatusBadge tone={state?.tone ?? "neutral"}>
                  {t(`gitCredentials.githubApp.state.${state?.key ?? "unknown"}`)}
                </StatusBadge>
              </span>
              <Button variant="outline" size="sm" onClick={() => setInstallationToUnlink(installation)}>
                {t("gitCredentials.githubApp.unlink")}
              </Button>
            </li>
          );
        })}
      </ul>
      {listQuery.data && installations.length === 0 && (
        <p className="text-sm text-muted-foreground">{t("gitCredentials.githubApp.empty")}</p>
      )}

      <ConfirmDialog
        open={installationToUnlink !== null}
        onOpenChange={(open) => {
          if (!open) setInstallationToUnlink(null);
        }}
        title={t("gitCredentials.githubApp.unlinkTitle")}
        description={t("gitCredentials.githubApp.unlinkDescription", { account: installationToUnlink?.accountLogin })}
        confirmLabel={t("gitCredentials.githubApp.unlinkConfirm")}
        cancelLabel={t("common.cancel")}
        pending={unlinkMutation.isPending}
        onConfirm={() => installationToUnlink && unlinkMutation.mutate(installationToUnlink.githubInstallationId)}
      />
    </section>
  );
}
