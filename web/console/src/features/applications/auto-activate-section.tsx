import { type ApiClients, getErrorMessage } from "@minerva/api-client";
import { useTranslation } from "@minerva/i18n";
import { Switch, useToast } from "@minerva/ui";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import React from "react";
import { SettingsSection } from "../../lib/settings-section";

interface AutoActivateSectionProps {
  apiClients: ApiClients;
  projectId: string;
  environmentId: string;
}

// Auto-activate belongs to the Environment, not the Application, and takes
// effect the moment it is toggled (DES-23: toggles save immediately).
export function AutoActivateSection({
  apiClients,
  projectId,
  environmentId,
}: AutoActivateSectionProps): React.ReactElement {
  const { t } = useTranslation();
  const { toast } = useToast();
  const queryClient = useQueryClient();
  const queryKey = ["application", "auto-activate", projectId, environmentId];

  const current = useQuery({
    queryKey,
    queryFn: async () => (await apiClients.applicationAdmin.getAutoActivate({ projectId, environmentId })).autoActivate,
  });

  const mutation = useMutation({
    mutationFn: async (next: boolean) =>
      (await apiClients.applicationAdmin.setAutoActivate({ projectId, environmentId, autoActivate: next }))
        .autoActivate,
    onSuccess: (stored) => queryClient.setQueryData(queryKey, stored),
    onError: (error) =>
      toast({ title: getErrorMessage(error, t("applications.settings.autoActivate.failed")), variant: "destructive" }),
  });

  // The server value is the only source: a failed change leaves it as it was.
  const known = current.data !== undefined;
  const checked = mutation.isPending ? (mutation.variables ?? false) : (current.data ?? false);

  return (
    <SettingsSection
      title={t("applications.settings.autoActivate.title")}
      description={t("applications.settings.autoActivate.description")}
    >
      <div className="flex items-center gap-3">
        <Switch
          aria-label={t("applications.settings.autoActivate.label")}
          checked={checked}
          disabled={!known || mutation.isPending}
          onCheckedChange={(next) => mutation.mutate(next)}
        />
        <span className="text-sm">
          {!known
            ? current.isError
              ? t("applications.settings.autoActivate.unknown")
              : t("common.loading")
            : t(checked ? "applications.settings.autoActivate.on" : "applications.settings.autoActivate.off")}
        </span>
      </div>
      <p className="mt-2 text-xs text-muted-foreground">{t("applications.settings.autoActivate.immediate")}</p>
    </SettingsSection>
  );
}
