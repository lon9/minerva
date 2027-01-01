import { getErrorMessage, type KVEvictionPolicy, type KVPlan } from "@minerva/api-client";
import { useTranslation } from "@minerva/i18n";
import { Button, ConfirmDialog, FormField, Input, useToast } from "@minerva/ui";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import React, { useState } from "react";
import { useNavigate } from "react-router-dom";
import { useCurrentProject } from "../../lib/current-project-context";
import { useScopePaths } from "../../lib/routing/scope-paths";
import { SettingsSection } from "../../lib/settings-section";
import { nameWithShortId } from "../../lib/short-id";
import { invalidateKVStores, useKVContext } from "./kv-context";
import { EvictionField, PlanField } from "./kv-fields";
import { buildUpdate, dropsContents } from "./model";

// UI-side error handling only surfaces the server's decision; CheckPermission on the server is the
// sole authorization check (web-console-design.md 9章).
export function KVSettings(): React.ReactElement {
  const { t } = useTranslation();
  const { toast } = useToast();
  const navigate = useNavigate();
  const queryClient = useQueryClient();
  const paths = useScopePaths();
  const { projectId, environmentId } = useCurrentProject();
  const { store, apiClients } = useKVContext();
  const [displayName, setDisplayName] = useState(store.displayName);
  const [plan, setPlan] = useState<KVPlan>(store.plan);
  const [evictionPolicy, setEvictionPolicy] = useState<KVEvictionPolicy>(store.evictionPolicy);
  const [confirmingSave, setConfirmingSave] = useState(false);
  const [confirmingDelete, setConfirmingDelete] = useState(false);

  const { resource, paths: maskPaths } = buildUpdate(store, { displayName, plan, evictionPolicy });
  const losesContents = dropsContents(maskPaths);

  // UpdateKVStore changes only the paths named in the update mask, so the form sends just what moved.
  const saveMutation = useMutation({
    mutationFn: async () =>
      await apiClients.kvAdmin.updateKVStore({
        projectId,
        environmentId,
        kvStoreId: store.kvStoreId,
        resource: { ...resource, etag: store.etag },
        updateMask: { paths: maskPaths },
      }),
    onSuccess: () => {
      setConfirmingSave(false);
      toast({ title: t("kv.settings.saved") });
      return invalidateKVStores(queryClient);
    },
    onError: (error) => {
      setConfirmingSave(false);
      toast({ title: getErrorMessage(error, t("kv.settings.failed")), variant: "destructive" });
      // A refused save may mean the etag is out of date: read the store again.
      return invalidateKVStores(queryClient);
    },
  });

  const deleteMutation = useMutation({
    mutationFn: async () =>
      await apiClients.kvAdmin.deleteKVStore({ projectId, environmentId, kvStoreId: store.kvStoreId }),
    onSuccess: (response) => {
      setConfirmingDelete(false);
      const revisions = response.referencingConfigRevisions;
      toast({
        title: t("kv.settings.danger.deleted"),
        description:
          revisions.length === 0
            ? undefined
            : t("kv.settings.danger.deletedWithRevisions", { revisions: revisions.join(", ") }),
      });
      void invalidateKVStores(queryClient);
      navigate(paths.environment("kv"));
    },
    onError: (error) => {
      setConfirmingDelete(false);
      toast({ title: getErrorMessage(error, t("kv.settings.danger.failed")), variant: "destructive" });
    },
  });

  // A change that recreates the Pod asks first, because the contents are in memory only.
  const handleSave = (event: React.FormEvent): void => {
    event.preventDefault();
    if (losesContents) setConfirmingSave(true);
    else saveMutation.mutate();
  };

  const busy = saveMutation.isPending || deleteMutation.isPending;

  return (
    <div className="grid max-w-3xl gap-6">
      <form className="grid gap-6" onSubmit={handleSave}>
        <SettingsSection title={t("kv.settings.general.title")} description={t("kv.settings.general.description")}>
          <div className="grid gap-4 sm:grid-cols-2">
            <FormField label={t("kv.nameLabel")} className="sm:col-span-2">
              {(controlProps) => (
                <Input {...controlProps} value={displayName} onChange={(e) => setDisplayName(e.target.value)} />
              )}
            </FormField>
            <PlanField plan={plan} onChange={setPlan} />
            <EvictionField policy={evictionPolicy} onChange={setEvictionPolicy} />
          </div>
          {losesContents ? <p className="mt-3 text-sm text-warning">{t("kv.settings.dropsContents")}</p> : null}
        </SettingsSection>
        <div>
          <Button type="submit" disabled={busy || maskPaths.length === 0 || displayName === ""}>
            {t("kv.settings.save")}
          </Button>
        </div>
      </form>

      <SettingsSection title={t("kv.settings.danger.title")} description={t("kv.settings.danger.description")}>
        <Button variant="destructive" disabled={busy} onClick={() => setConfirmingDelete(true)}>
          {t("kv.settings.danger.delete")}
        </Button>
      </SettingsSection>

      <ConfirmDialog
        open={confirmingSave}
        onOpenChange={setConfirmingSave}
        title={t("kv.settings.saveConfirm.title")}
        description={t("kv.settings.saveConfirm.description", { name: store.displayName })}
        confirmLabel={t("kv.settings.saveConfirm.confirm")}
        cancelLabel={t("common.cancel")}
        pending={saveMutation.isPending}
        onConfirm={() => saveMutation.mutate()}
      />
      <ConfirmDialog
        open={confirmingDelete}
        onOpenChange={setConfirmingDelete}
        title={t("kv.settings.danger.confirmTitle")}
        description={t("kv.settings.danger.confirmDescription", {
          name: nameWithShortId(store.displayName, store.kvStoreId),
        })}
        confirmLabel={t("kv.settings.danger.confirm")}
        cancelLabel={t("common.cancel")}
        confirmText={store.displayName}
        typeToConfirmLabel={t("kv.settings.danger.typeToConfirm", { name: store.displayName })}
        pending={deleteMutation.isPending}
        onConfirm={() => deleteMutation.mutate()}
      />
    </div>
  );
}
