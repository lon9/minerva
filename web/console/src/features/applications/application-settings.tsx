import { ApplicationAuth, getErrorMessage } from "@minerva/api-client";
import { useTranslation } from "@minerva/i18n";
import { Button, ConfirmDialog, Select, useToast } from "@minerva/ui";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import React, { useState } from "react";
import { useNavigate } from "react-router-dom";
import { useCurrentProject } from "../../lib/current-project-context";
import { useScopePaths } from "../../lib/routing/scope-paths";
import { SettingsSection } from "../../lib/settings-section";
import { nameWithShortId } from "../../lib/short-id";
import { CustomDomains } from "../custom-domains/custom-domains";
import { invalidateApplications, useApplicationContext } from "./application-context";
import { AutoActivateSection } from "./auto-activate-section";
import { type AutoBuildValues, GitPushEditor } from "./git-push-editor";
import { ScalingEditor, type ScalingValues } from "./scaling-editor";
import { useAccessOptions } from "./use-access-options";
import { VolumesEditor } from "./volumes-editor";

// UI-side error handling only surfaces the server's decision; CheckPermission
// on the server is the sole authorization check (web-console-design.md 9章).
export function ApplicationSettings(): React.ReactElement {
  const { t } = useTranslation();
  const { toast } = useToast();
  const navigate = useNavigate();
  const queryClient = useQueryClient();
  const paths = useScopePaths();
  const { projectId, environmentId } = useCurrentProject();
  const { application, apiClients } = useApplicationContext();
  const accessOptions = useAccessOptions();
  const [confirmingDelete, setConfirmingDelete] = useState(false);
  const [confirmingPublic, setConfirmingPublic] = useState(false);
  const [accessDraft, setAccessDraft] = useState<ApplicationAuth | null>(null);
  const access = accessDraft ?? application.accessAuth;
  const target = { projectId, environmentId, applicationId: application.applicationId };

  // Each section updates one field group, so a failed save never clobbers another section.
  const updateMutation = useMutation({
    mutationFn: async ({
      resource,
      path,
    }: {
      resource: Record<string, unknown>;
      path: string;
      saved: string;
      failed: string;
    }) =>
      await apiClients.applicationAdmin.updateApplication({
        ...target,
        resource: { ...resource, etag: application.etag },
        updateMask: { paths: [path] },
      }),
    onSuccess: (_result, { saved }) => {
      toast({ title: t(saved) });
      return invalidateApplications(queryClient);
    },
    // A refused save may mean the etag is out of date: read the Application again.
    onError: (error, { failed }) => {
      toast({ title: getErrorMessage(error, t(failed)), variant: "destructive" });
      return invalidateApplications(queryClient);
    },
  });

  const deleteMutation = useMutation({
    mutationFn: async () => await apiClients.applicationAdmin.deleteApplication(target),
    onSuccess: () => {
      setConfirmingDelete(false);
      toast({ title: t("applications.settings.danger.deleted") });
      void invalidateApplications(queryClient);
      navigate(paths.environment("applications"));
    },
    onError: (error) => {
      setConfirmingDelete(false);
      toast({ title: getErrorMessage(error, t("applications.settings.danger.failed")), variant: "destructive" });
    },
  });

  const saveAccess = (): void => {
    if (access === ApplicationAuth.PUBLIC) {
      setConfirmingPublic(true);
      return;
    }
    commitAccess();
  };
  const commitAccess = (): void => {
    setConfirmingPublic(false);
    updateMutation.mutate(
      {
        resource: { accessAuth: access },
        path: "access_auth",
        saved: "applications.settings.access.saved",
        failed: "applications.settings.access.failed",
      },
      { onSuccess: () => setAccessDraft(null) },
    );
  };

  const busy = updateMutation.isPending || deleteMutation.isPending;

  return (
    <div className="grid max-w-3xl gap-6">
      <SettingsSection
        title={t("applications.settings.access.title")}
        description={t("applications.settings.access.description")}
      >
        <div className="grid max-w-md gap-3">
          <Select
            aria-label={t("applications.accessLabel")}
            options={accessOptions}
            value={String(access)}
            disabled={busy}
            onValueChange={(next) => setAccessDraft(Number(next) as ApplicationAuth)}
          />
          <div>
            <Button disabled={busy || access === application.accessAuth} onClick={saveAccess}>
              {t("applications.settings.access.save")}
            </Button>
          </div>
        </div>
      </SettingsSection>

      <AutoActivateSection apiClients={apiClients} projectId={projectId} environmentId={environmentId} />

      <SettingsSection
        title={t("applications.settings.scaling.title")}
        description={t("applications.settings.scaling.description")}
      >
        <ScalingEditor
          current={application.scaling}
          disabled={busy}
          onSave={(scaling: ScalingValues) =>
            updateMutation.mutate({
              resource: { scaling },
              path: "scaling",
              saved: "applications.settings.scaling.saved",
              failed: "applications.settings.scaling.failed",
            })
          }
        />
      </SettingsSection>

      <SettingsSection
        title={t("applications.settings.volumes.title")}
        description={t("applications.settings.volumes.description")}
      >
        <VolumesEditor
          apiClients={apiClients}
          projectId={projectId}
          environmentId={environmentId}
          current={application.volumes}
          disabled={busy}
          onSave={(volumes) =>
            updateMutation.mutate({
              resource: { volumes },
              path: "volumes",
              saved: "applications.settings.volumes.saved",
              failed: "applications.settings.volumes.failed",
            })
          }
        />
      </SettingsSection>

      <SettingsSection
        title={t("applications.settings.gitPush.title")}
        description={t("applications.settings.gitPush.description")}
      >
        <GitPushEditor
          apiClients={apiClients}
          projectId={projectId}
          environmentId={environmentId}
          applicationId={application.applicationId}
          current={application.autoBuild}
          disabled={busy}
          onSave={(autoBuild: AutoBuildValues) =>
            updateMutation.mutate({
              resource: { autoBuild },
              path: "auto_build",
              saved: "applications.settings.gitPush.saved",
              failed: "applications.settings.gitPush.failed",
            })
          }
        />
      </SettingsSection>

      <SettingsSection title={t("applications.settings.domains.title")}>
        <CustomDomains
          apiClients={apiClients}
          projectId={projectId}
          environmentId={environmentId}
          target={{ kind: "application", id: application.applicationId }}
        />
      </SettingsSection>

      <SettingsSection
        title={t("applications.settings.danger.title")}
        description={t("applications.settings.danger.description")}
      >
        <Button variant="destructive" disabled={busy} onClick={() => setConfirmingDelete(true)}>
          {t("applications.settings.danger.delete")}
        </Button>
      </SettingsSection>

      <ConfirmDialog
        open={confirmingPublic}
        onOpenChange={setConfirmingPublic}
        title={t("applications.settings.access.confirmPublicTitle")}
        description={t("applications.settings.access.confirmPublicDescription")}
        confirmLabel={t("applications.settings.access.confirmPublic")}
        cancelLabel={t("common.cancel")}
        onConfirm={commitAccess}
      />

      <ConfirmDialog
        open={confirmingDelete}
        onOpenChange={setConfirmingDelete}
        title={t("applications.settings.danger.confirmTitle")}
        description={t("applications.settings.danger.confirmDescription", {
          name: nameWithShortId(application.displayName, application.applicationId),
        })}
        confirmLabel={t("applications.settings.danger.confirm")}
        cancelLabel={t("common.cancel")}
        confirmText={application.displayName}
        typeToConfirmLabel={t("applications.settings.danger.typeToConfirm", { name: application.displayName })}
        pending={deleteMutation.isPending}
        onConfirm={() => deleteMutation.mutate()}
      />
    </div>
  );
}
