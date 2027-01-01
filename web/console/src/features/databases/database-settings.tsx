import { DatabasePlan, getErrorMessage } from "@minerva/api-client";
import { useTranslation } from "@minerva/i18n";
import { Button, ConfirmDialog, FormField, Input, Select, useToast } from "@minerva/ui";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import React, { useState } from "react";
import { useNavigate } from "react-router-dom";
import { useCurrentProject } from "../../lib/current-project-context";
import { useScopePaths } from "../../lib/routing/scope-paths";
import { SettingsSection } from "../../lib/settings-section";
import { nameWithShortId } from "../../lib/short-id";
import { invalidateDatabases, useDatabaseContext } from "./database-context";
import { CheckboxField, PlanField, StorageField } from "./database-plan-fields";
import { buildUpdate, hasVector, POSTGRES_VERSIONS, planMaxStorageGb } from "./model";

type StorageProblem = "integer" | "shrink" | "cap" | null;

function storageProblemOf(storageGb: number, currentGb: number, planCap: number): StorageProblem {
  if (!Number.isInteger(storageGb)) return "integer";
  if (storageGb < currentGb) return "shrink";
  if (storageGb > planCap) return "cap";
  return null;
}

// UI-side error handling only surfaces the server's decision; CheckPermission
// on the server is the sole authorization check (web-console-design.md 9章).
export function DatabaseSettings(): React.ReactElement {
  const { t } = useTranslation();
  const { toast } = useToast();
  const navigate = useNavigate();
  const queryClient = useQueryClient();
  const paths = useScopePaths();
  const { projectId, environmentId } = useCurrentProject();
  const { db, apiClients } = useDatabaseContext();
  const [displayName, setDisplayName] = useState(db.displayName);
  const [version, setVersion] = useState(db.version);
  const [plan, setPlan] = useState<DatabasePlan>(db.plan);
  const [storage, setStorage] = useState(String(db.storageGb));
  const [highAvailability, setHighAvailability] = useState(db.highAvailability);
  const [deletionProtection, setDeletionProtection] = useState(db.deletionProtection);
  const [vector, setVector] = useState(hasVector(db));
  const [confirmingDelete, setConfirmingDelete] = useState(false);

  const storageGb = Number(storage);
  const planCap = planMaxStorageGb(plan);
  const storageProblem = storageProblemOf(storageGb, db.storageGb, planCap);
  // Versions only go up: offer the current major and newer ones.
  const versionOptions = POSTGRES_VERSIONS.filter((v) => Number(v) >= Number(db.version)).map((v) => ({
    value: v,
    label: v,
  }));

  const { resource, paths: maskPaths } = buildUpdate(db, {
    displayName,
    version,
    plan,
    storageGb,
    highAvailability,
    deletionProtection,
    vector,
  });

  // UpdateDatabase changes only the paths named in the field mask, so the form sends just what moved.
  const saveMutation = useMutation({
    mutationFn: async () =>
      await apiClients.databaseAdmin.updateDatabase({
        projectId,
        environmentId,
        databaseId: db.databaseId,
        resource: { ...resource, etag: db.etag },
        updateMask: { paths: maskPaths },
      }),
    onSuccess: () => {
      toast({ title: t("databases.settings.saved") });
      return invalidateDatabases(queryClient);
    },
    // A refused save may mean the etag is out of date: read the Database again.
    onError: (error) => {
      toast({ title: getErrorMessage(error, t("databases.settings.failed")), variant: "destructive" });
      return invalidateDatabases(queryClient);
    },
  });

  const deleteMutation = useMutation({
    mutationFn: async () =>
      await apiClients.databaseAdmin.deleteDatabase({ projectId, environmentId, databaseId: db.databaseId }),
    onSuccess: (response) => {
      setConfirmingDelete(false);
      const revisions = response.referencingConfigRevisions;
      toast({
        title: t("databases.settings.danger.deleted"),
        description:
          revisions.length === 0
            ? undefined
            : t("databases.settings.danger.deletedWithRevisions", { revisions: revisions.join(", ") }),
      });
      void invalidateDatabases(queryClient);
      navigate(paths.environment("databases"));
    },
    onError: (error) => {
      setConfirmingDelete(false);
      toast({ title: getErrorMessage(error, t("databases.settings.danger.failed")), variant: "destructive" });
    },
  });

  const handleSave = (event: React.FormEvent): void => {
    event.preventDefault();
    saveMutation.mutate();
  };

  const busy = saveMutation.isPending || deleteMutation.isPending;

  return (
    <div className="grid max-w-3xl gap-6">
      <form className="grid gap-6" onSubmit={handleSave}>
        <SettingsSection
          title={t("databases.settings.general.title")}
          description={t("databases.settings.general.description")}
        >
          <div className="grid gap-4 sm:grid-cols-2">
            <FormField label={t("databases.nameLabel")} className="sm:col-span-2">
              {(controlProps) => (
                <Input {...controlProps} value={displayName} onChange={(e) => setDisplayName(e.target.value)} />
              )}
            </FormField>
            <PlanField plan={plan} onChange={setPlan} />
            <StorageField
              value={storage}
              onChange={setStorage}
              min={db.storageGb}
              error={
                storageProblem === null
                  ? undefined
                  : t(`databases.settings.storageProblem.${storageProblem}`, { max: planCap })
              }
            />
            <FormField
              label={t("databases.versionLabel")}
              hint={version !== db.version ? t("databases.settings.upgradeWarning") : undefined}
              className="sm:col-span-2"
            >
              {(controlProps) => (
                <Select {...controlProps} options={versionOptions} value={version} onValueChange={setVersion} />
              )}
            </FormField>
          </div>
        </SettingsSection>

        <SettingsSection title={t("databases.settings.options.title")}>
          <div className="grid gap-2">
            <CheckboxField
              label={t("databases.highAvailability")}
              checked={highAvailability}
              onChange={setHighAvailability}
            />
            <CheckboxField
              label={t("databases.deletionProtection")}
              checked={deletionProtection}
              onChange={setDeletionProtection}
            />
            <CheckboxField
              label={t("databases.vectorExtension")}
              checked={vector}
              onChange={setVector}
              disabled={hasVector(db)}
            />
          </div>
        </SettingsSection>

        <div>
          <Button
            type="submit"
            disabled={busy || maskPaths.length === 0 || storageProblem !== null || displayName === ""}
          >
            {t("databases.settings.save")}
          </Button>
        </div>
      </form>

      <SettingsSection
        title={t("databases.settings.danger.title")}
        description={t("databases.settings.danger.description")}
      >
        {db.deletionProtection ? (
          <p className="mb-3 text-sm text-muted-foreground">{t("databases.settings.danger.protected")}</p>
        ) : null}
        <Button
          variant="destructive"
          disabled={busy || db.deletionProtection}
          onClick={() => setConfirmingDelete(true)}
        >
          {t("databases.settings.danger.delete")}
        </Button>
      </SettingsSection>

      <ConfirmDialog
        open={confirmingDelete}
        onOpenChange={setConfirmingDelete}
        title={t("databases.settings.danger.confirmTitle")}
        description={t("databases.settings.danger.confirmDescription", {
          name: nameWithShortId(db.displayName, db.databaseId),
        })}
        confirmLabel={t("databases.settings.danger.confirm")}
        cancelLabel={t("common.cancel")}
        confirmText={db.displayName}
        typeToConfirmLabel={t("databases.settings.danger.typeToConfirm", { name: db.displayName })}
        pending={deleteMutation.isPending}
        onConfirm={() => deleteMutation.mutate()}
      />
    </div>
  );
}
