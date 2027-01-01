import { type ApiClients, type Function as FunctionResource, getErrorMessage } from "@minerva/api-client";
import { useTranslation } from "@minerva/i18n";
import { useToast } from "@minerva/ui";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { useCurrentProject } from "../../lib/current-project-context";
import { invalidateFunctions } from "./function-context";

type UpdateRequest = Parameters<ApiClients["functionAdmin"]["updateFunction"]>[0];
// The plain-object form of the settings, which is what callers build (the Message form needs $typeName).
type SettingsInit = Omit<
  Exclude<NonNullable<NonNullable<UpdateRequest["resource"]>["settings"]>, { $typeName: string }>,
  "$typeName"
>;
type SettingsPatch = Partial<SettingsInit>;

const SETTING_PATHS: Record<keyof SettingsInit, string> = {
  displayName: "settings.display_name",
  concurrency: "settings.concurrency",
  timeoutSeconds: "settings.timeout_seconds",
  scaling: "settings.scaling",
  resources: "settings.resources",
  invocationAuth: "settings.invocation_auth",
  schedules: "settings.schedules",
  triggers: "settings.triggers",
};

// The update_mask paths of the settings a patch sets, so a section that edits
// one field group leaves the others (and anything changed since) alone.
export function maskPaths(patch: SettingsPatch): string[] {
  return (Object.keys(patch) as (keyof SettingsInit)[]).map((key) => SETTING_PATHS[key]);
}

/** Saves one field group of a Function's settings and reports the outcome in a toast. */
export function useUpdateFunctionSettings(
  apiClients: ApiClients,
  fn: FunctionResource,
  messages: { saved: string; failed: string },
) {
  const { t } = useTranslation();
  const { toast } = useToast();
  const queryClient = useQueryClient();
  const { projectId, environmentId } = useCurrentProject();
  return useMutation({
    mutationFn: async (patch: SettingsPatch) =>
      await apiClients.functionAdmin.updateFunction({
        projectId,
        environmentId,
        functionId: fn.functionId,
        resource: { etag: fn.etag, settings: patch },
        updateMask: { paths: maskPaths(patch) },
      }),
    onSuccess: () => {
      toast({ title: t(messages.saved) });
      return invalidateFunctions(queryClient);
    },
    onError: (error) => {
      toast({ title: getErrorMessage(error, t(messages.failed)), variant: "destructive" });
      return invalidateFunctions(queryClient);
    },
  });
}
