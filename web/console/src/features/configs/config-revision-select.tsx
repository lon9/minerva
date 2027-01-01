import { type ApiClients, type ConfigRevision, getErrorMessage } from "@minerva/api-client";
import { useTranslation } from "@minerva/i18n";
import { FormField, Select } from "@minerva/ui";
import { useQuery } from "@tanstack/react-query";
import React from "react";

interface ConfigRevisionSelectProps {
  apiClients: ApiClients;
  projectId: string;
  environmentId: string;
  label: string;
  value: string;
  onChange: (revisionName: string) => void;
}

// A select item cannot carry an empty value, so "no config" gets a sentinel.
const NO_CONFIG = "__none__";

// Newest revision of each config first, so the usual choice is at the top of its group.
function byConfigThenNewest(a: ConfigRevision, b: ConfigRevision): number {
  return a.configName === b.configName ? b.revision - a.revision : a.configName.localeCompare(b.configName);
}

/**
 * Picks the ConfigRevision a Release or Function version expands into its
 * environment (config_ref). An empty value means none. A value that is not in
 * the list (still loading, or deleted since) stays selectable so saving a form
 * never silently drops it.
 */
export function ConfigRevisionSelect({
  apiClients,
  projectId,
  environmentId,
  label,
  value,
  onChange,
}: ConfigRevisionSelectProps): React.ReactElement {
  const { t } = useTranslation();
  const query = useQuery({
    queryKey: ["config-revisions", projectId, environmentId],
    queryFn: async () => await apiClients.configAdmin.listConfigRevisions({ projectId, environmentId }),
    enabled: projectId !== "" && environmentId !== "",
  });
  const revisions = [...(query.data?.configRevisions ?? [])].sort(byConfigThenNewest);
  const known = revisions.some((r) => r.name === value);

  return (
    <FormField
      label={label}
      error={query.error ? getErrorMessage(query.error, t("configs.select.loadFailed")) : undefined}
    >
      {(controlProps) => (
        <Select
          {...controlProps}
          options={[
            { value: NO_CONFIG, label: t("configs.select.none") },
            ...(value !== "" && !known ? [{ value, label: value }] : []),
            ...revisions.map((r) => ({ value: r.name, label: r.name })),
          ]}
          value={value === "" ? NO_CONFIG : value}
          onValueChange={(next) => onChange(next === NO_CONFIG ? "" : next)}
        />
      )}
    </FormField>
  );
}
