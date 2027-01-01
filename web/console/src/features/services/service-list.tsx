import { type ApiClients, getErrorMessage, ResourcePhase } from "@minerva/api-client";
import { useTranslation } from "@minerva/i18n";
import { Button, PageHeader } from "@minerva/ui";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import React, { useState } from "react";
import { useCurrentProject } from "../../lib/current-project-context";
import { ScopeRequired } from "../../lib/scope-required";
import { enableServiceAndSettle } from "./enable-service";

interface ServiceListProps {
  apiClients: ApiClients;
}

function dependencyNote(required: readonly string[], optional: readonly string[]): string {
  const parts: string[] = [];
  if (required.length > 0) parts.push(`needs ${required.join(", ")}`);
  if (optional.length > 0) parts.push(`optional: ${optional.join(", ")}`);
  return parts.join("; ");
}

export function ServiceList({ apiClients }: ServiceListProps): React.ReactElement {
  const { t } = useTranslation();
  const { projectId } = useCurrentProject();
  const [actionError, setActionError] = useState("");
  const queryClient = useQueryClient();
  const queryKey = ["enabled-services", projectId];

  const { data, error } = useQuery({
    queryKey,
    queryFn: async () => await apiClients.projectAdmin.listEnabledServices({ projectId }),
    enabled: projectId !== "",
    // Until every enablement is active, the state is still changing.
    refetchInterval: (query) =>
      query.state.data?.enabledServices.some((s) => s.status?.phase === ResourcePhase.IN_PROGRESS) ? 1000 : false,
  });
  const enabling = new Set(
    (data?.enabledServices ?? [])
      .filter((s) => s.status?.phase === ResourcePhase.IN_PROGRESS)
      .map((s) => s.serviceName),
  );
  const enabled = new Set((data?.enabledServices ?? []).map((s) => s.serviceName));

  // What a Project can enable comes from the server, which reads each
  // service's own declaration (description, dependencies) from the IAM
  // registry, so a newly registered service shows up without a console change.
  const { data: availableData, error: availableError } = useQuery({
    queryKey: ["available-services", projectId],
    queryFn: async () => await apiClients.projectAdmin.listAvailableServices({ projectId }),
    enabled: projectId !== "",
  });
  const available = availableData?.services ?? [];

  // Authorization is decided by the server only (web-console-design.md 9章);
  // the UI just shows its answer.
  const toggleMutation = useMutation({
    mutationFn: async ({ serviceName, enable }: { serviceName: string; enable: boolean }) => {
      setActionError("");
      if (enable) await enableServiceAndSettle(apiClients, projectId, serviceName);
      else await apiClients.projectAdmin.disableService({ projectId, serviceName });
    },
    onSuccess: () => queryClient.invalidateQueries({ queryKey }),
    onError: (e: unknown) => setActionError(getErrorMessage(e, "Failed to update service")),
  });

  if (projectId === "") {
    return (
      <div className="p-8">
        <PageHeader title={t("nav.services")} />
        <ScopeRequired scope="project" purpose="manage its services" />
      </div>
    );
  }

  const loadError = error ?? availableError;
  const message = actionError || (loadError ? getErrorMessage(loadError, "Failed to load services") : "");

  return (
    <div className="p-8">
      <PageHeader title={t("nav.services")} />

      {toggleMutation.isPending && toggleMutation.variables?.enable && (
        <p role="status" className="mb-4">
          {t("services.settling")}
        </p>
      )}

      {message && (
        <div className="mb-4 p-4 border border-destructive/40 bg-destructive-muted rounded text-destructive">
          Error: {message}
        </div>
      )}

      <div className="overflow-x-auto">
        <table className="w-full border-collapse border border-input">
          <thead className="bg-muted">
            <tr>
              <th className="border border-input p-2 text-left">Service</th>
              <th className="border border-input p-2 text-left">Description</th>
              <th className="border border-input p-2 text-left">Status</th>
              <th className="border border-input p-2 text-left">Actions</th>
            </tr>
          </thead>
          <tbody>
            {available.map((service) => {
              const isEnabled = enabled.has(service.serviceName);
              const note = dependencyNote(service.requiredServices, service.optionalServices);
              return (
                <tr key={service.serviceName} className="hover:bg-muted/50">
                  <td className="border border-input p-2">{service.serviceName}</td>
                  <td className="border border-input p-2">
                    {service.description}
                    {note && <span className="block text-sm text-muted-foreground">({note})</span>}
                  </td>
                  <td className="border border-input p-2">
                    {enabling.has(service.serviceName) ? "Enabling" : isEnabled ? "Enabled" : "Disabled"}
                  </td>
                  <td className="border border-input p-2">
                    <Button
                      variant={isEnabled ? "outline" : "default"}
                      size="sm"
                      aria-label={`${isEnabled ? "Disable" : "Enable"} ${service.serviceName}`}
                      disabled={toggleMutation.isPending}
                      onClick={() => toggleMutation.mutate({ serviceName: service.serviceName, enable: !isEnabled })}
                    >
                      {isEnabled ? "Disable" : "Enable"}
                    </Button>
                  </td>
                </tr>
              );
            })}
          </tbody>
        </table>
      </div>
    </div>
  );
}
