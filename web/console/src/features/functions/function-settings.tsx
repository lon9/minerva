import { FunctionAuth, getErrorMessage, type ResourceRequirements } from "@minerva/api-client";
import { useTranslation } from "@minerva/i18n";
import { Button, ConfirmDialog, FormField, Input, Select, useToast } from "@minerva/ui";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import React, { useState } from "react";
import { useNavigate } from "react-router-dom";
import { useCurrentProject } from "../../lib/current-project-context";
import { useScopePaths } from "../../lib/routing/scope-paths";
import { SettingsSection } from "../../lib/settings-section";
import { nameWithShortId } from "../../lib/short-id";
import { CustomDomains } from "../custom-domains/custom-domains";
import { invalidateFunctions, useFunctionContext } from "./function-context";
import { useAuthOptions } from "./function-model";
import { useUpdateFunctionSettings } from "./function-settings-update";

// All four quantities empty means "platform default": no resources at all.
function buildResources(
  cpuRequest: string,
  memoryRequest: string,
  cpuLimit: string,
  memoryLimit: string,
): ResourceRequirements | undefined {
  if (![cpuRequest, memoryRequest, cpuLimit, memoryLimit].some((quantity) => quantity !== "")) return undefined;
  return {
    requests: { cpu: cpuRequest, memory: memoryRequest },
    limits: { cpu: cpuLimit, memory: memoryLimit },
  } as ResourceRequirements;
}

// UI-side error handling only surfaces the server's decision; CheckPermission
// on the server is the sole authorization check (web-console-design.md 9章).
export function FunctionSettings(): React.ReactElement {
  const { t } = useTranslation();
  const { toast } = useToast();
  const navigate = useNavigate();
  const queryClient = useQueryClient();
  const paths = useScopePaths();
  const { projectId, environmentId } = useCurrentProject();
  const { fn, apiClients } = useFunctionContext();
  const authOptions = useAuthOptions();
  const current = fn.settings;
  const [displayName, setDisplayName] = useState(current?.displayName ?? "");
  const [concurrency, setConcurrency] = useState(String(current?.concurrency ?? 1));
  const [timeoutSeconds, setTimeoutSeconds] = useState(String(current?.timeoutSeconds ?? 30));
  const [minInstances, setMinInstances] = useState(String(current?.scaling?.minInstances ?? 0));
  const [maxInstances, setMaxInstances] = useState(String(current?.scaling?.maxInstances ?? 10));
  const [invocationAuth, setInvocationAuth] = useState(String(current?.invocationAuth ?? FunctionAuth.IAM));
  const [cpuRequest, setCpuRequest] = useState(current?.resources?.requests?.cpu ?? "");
  const [memoryRequest, setMemoryRequest] = useState(current?.resources?.requests?.memory ?? "");
  const [cpuLimit, setCpuLimit] = useState(current?.resources?.limits?.cpu ?? "");
  const [memoryLimit, setMemoryLimit] = useState(current?.resources?.limits?.memory ?? "");
  const [confirmingDelete, setConfirmingDelete] = useState(false);

  const update = useUpdateFunctionSettings(apiClients, fn, {
    saved: "functions.settings.saved",
    failed: "functions.settings.failed",
  });

  const deleteMutation = useMutation({
    mutationFn: async () =>
      await apiClients.functionAdmin.deleteFunction({ projectId, environmentId, functionId: fn.functionId }),
    onSuccess: () => {
      setConfirmingDelete(false);
      toast({ title: t("functions.settings.danger.deleted") });
      void invalidateFunctions(queryClient);
      navigate(paths.environment("functions"));
    },
    onError: (error) => {
      setConfirmingDelete(false);
      toast({ title: getErrorMessage(error, t("functions.settings.danger.failed")), variant: "destructive" });
    },
  });

  const handleSave = (event: React.FormEvent): void => {
    event.preventDefault();
    update.mutate({
      displayName,
      concurrency: Number(concurrency),
      timeoutSeconds: Number(timeoutSeconds),
      scaling: { minInstances: Number(minInstances), maxInstances: Number(maxInstances) },
      invocationAuth: Number(invocationAuth) as FunctionAuth,
      resources: buildResources(cpuRequest, memoryRequest, cpuLimit, memoryLimit),
    });
  };

  const numberField = (label: string, value: string, set: (v: string) => void): React.ReactElement => (
    <FormField label={label}>
      {(controlProps) => <Input {...controlProps} type="number" value={value} onChange={(e) => set(e.target.value)} />}
    </FormField>
  );

  const quantityField = (
    label: string,
    value: string,
    set: (v: string) => void,
    placeholder: string,
  ): React.ReactElement => (
    <FormField label={label}>
      {(controlProps) => (
        <Input {...controlProps} placeholder={placeholder} value={value} onChange={(e) => set(e.target.value)} />
      )}
    </FormField>
  );

  // Save stays off until a field differs from what the server holds.
  const stored = [
    current?.displayName ?? "",
    String(current?.concurrency ?? 1),
    String(current?.timeoutSeconds ?? 30),
    String(current?.scaling?.minInstances ?? 0),
    String(current?.scaling?.maxInstances ?? 10),
    String(current?.invocationAuth ?? FunctionAuth.IAM),
    current?.resources?.requests?.cpu ?? "",
    current?.resources?.requests?.memory ?? "",
    current?.resources?.limits?.cpu ?? "",
    current?.resources?.limits?.memory ?? "",
  ];
  const edited = [
    displayName,
    concurrency,
    timeoutSeconds,
    minInstances,
    maxInstances,
    invocationAuth,
    cpuRequest,
    memoryRequest,
    cpuLimit,
    memoryLimit,
  ];
  const changed = edited.some((value, i) => value !== stored[i]);

  const busy = update.isPending || deleteMutation.isPending;

  return (
    <div className="grid max-w-3xl gap-6">
      <form className="grid gap-6" onSubmit={handleSave}>
        <SettingsSection
          title={t("functions.settings.general.title")}
          description={t("functions.settings.general.description")}
        >
          <div className="grid gap-4 sm:grid-cols-2">
            <FormField label={t("functions.settings.general.displayName")} className="sm:col-span-2">
              {(controlProps) => (
                <Input {...controlProps} value={displayName} onChange={(e) => setDisplayName(e.target.value)} />
              )}
            </FormField>
            <FormField label={t("functions.settings.general.invocationAuth")} className="sm:col-span-2">
              {(controlProps) => (
                <Select
                  {...controlProps}
                  options={authOptions}
                  value={invocationAuth}
                  onValueChange={setInvocationAuth}
                />
              )}
            </FormField>
            {numberField(t("functions.settings.general.concurrency"), concurrency, setConcurrency)}
            {numberField(t("functions.settings.general.timeout"), timeoutSeconds, setTimeoutSeconds)}
            {numberField(t("functions.settings.general.minInstances"), minInstances, setMinInstances)}
            {numberField(t("functions.settings.general.maxInstances"), maxInstances, setMaxInstances)}
          </div>
        </SettingsSection>

        <SettingsSection
          title={t("functions.settings.resources.title")}
          description={t("functions.settings.resources.description")}
        >
          <div className="grid gap-4 sm:grid-cols-2">
            {quantityField(t("functions.settings.resources.cpuRequest"), cpuRequest, setCpuRequest, "100m")}
            {quantityField(t("functions.settings.resources.memoryRequest"), memoryRequest, setMemoryRequest, "128Mi")}
            {quantityField(t("functions.settings.resources.cpuLimit"), cpuLimit, setCpuLimit, "500m")}
            {quantityField(t("functions.settings.resources.memoryLimit"), memoryLimit, setMemoryLimit, "256Mi")}
          </div>
        </SettingsSection>

        <div>
          <Button type="submit" disabled={busy || !changed || displayName === ""}>
            {t("functions.settings.save")}
          </Button>
        </div>
      </form>

      <SettingsSection title={t("functions.settings.domains.title")}>
        <CustomDomains
          apiClients={apiClients}
          projectId={projectId}
          environmentId={environmentId}
          target={{ kind: "function", id: fn.functionId }}
        />
      </SettingsSection>

      <SettingsSection
        title={t("functions.settings.danger.title")}
        description={t("functions.settings.danger.description")}
      >
        <Button variant="destructive" disabled={busy} onClick={() => setConfirmingDelete(true)}>
          {t("functions.settings.danger.delete")}
        </Button>
      </SettingsSection>

      <ConfirmDialog
        open={confirmingDelete}
        onOpenChange={setConfirmingDelete}
        title={t("functions.settings.danger.confirmTitle")}
        description={t("functions.settings.danger.confirmDescription", {
          name: nameWithShortId(current?.displayName || fn.name, fn.functionId),
        })}
        confirmLabel={t("functions.settings.danger.confirm")}
        cancelLabel={t("common.cancel")}
        confirmText={current?.displayName || fn.name}
        typeToConfirmLabel={t("functions.settings.danger.typeToConfirm", { name: current?.displayName || fn.name })}
        pending={deleteMutation.isPending}
        onConfirm={() => deleteMutation.mutate()}
      />
    </div>
  );
}
