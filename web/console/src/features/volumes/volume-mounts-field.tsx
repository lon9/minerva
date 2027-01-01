import { type ApiClients, getErrorMessage } from "@minerva/api-client";
import { useTranslation } from "@minerva/i18n";
import { Button, Input, Select } from "@minerva/ui";
import { useQuery } from "@tanstack/react-query";
import React from "react";
import type { MountValue } from "./model";

interface VolumeMountsFieldProps {
  apiClients: ApiClients;
  projectId: string;
  environmentId: string;
  value: readonly MountValue[];
  onChange: (next: MountValue[]) => void;
  disabled?: boolean;
}

/**
 * Picks the Volumes an Application or Job mounts (ADR-0176) and where. The replica rule and the
 * refusal of overlapping users are the server's decision; this only tells the user about them.
 */
export function VolumeMountsField({
  apiClients,
  projectId,
  environmentId,
  value,
  onChange,
  disabled,
}: VolumeMountsFieldProps): React.ReactElement {
  const { t } = useTranslation();
  const query = useQuery({
    queryKey: ["volumes", projectId, environmentId, "options"],
    queryFn: async () => await apiClients.volumeAdmin.listVolumes({ projectId, environmentId }),
    enabled: projectId !== "" && environmentId !== "",
  });
  const volumes = query.data?.volumes ?? [];
  const label = (id: string): string => {
    const volume = volumes.find((v) => v.volumeId === id);
    return volume ? volume.name : id;
  };
  const update = (index: number, patch: Partial<MountValue>): void =>
    onChange(value.map((mount, i) => (i === index ? { ...mount, ...patch } : mount)));

  return (
    <div className="grid gap-2">
      <p className="text-sm text-muted-foreground">{t("volumes.mounts.hint")}</p>
      {query.error && (
        <p role="alert" className="text-sm text-destructive">
          {getErrorMessage(query.error, t("volumes.loadFailed"))}
        </p>
      )}
      {value.map((mount, index) => (
        // Rows have no identity of their own and are only added or removed at the end of an edit.
        // biome-ignore lint/suspicious/noArrayIndexKey: rows are positional
        <div key={index} className="flex items-center gap-2">
          <Select
            aria-label={t("volumes.mounts.volume")}
            className="w-48"
            disabled={disabled}
            options={[
              ...(mount.volumeId !== "" && !volumes.some((v) => v.volumeId === mount.volumeId)
                ? [{ value: mount.volumeId, label: label(mount.volumeId) }]
                : []),
              ...volumes.map((v) => ({ value: v.volumeId, label: v.name })),
            ]}
            value={mount.volumeId}
            placeholder={t("volumes.mounts.choose")}
            onValueChange={(next) => update(index, { volumeId: next })}
          />
          <Input
            aria-label={t("volumes.mounts.path")}
            className="font-mono"
            placeholder="/data"
            disabled={disabled}
            value={mount.mountPath}
            onChange={(e) => update(index, { mountPath: e.target.value })}
          />
          <Button
            type="button"
            variant="outline"
            size="sm"
            disabled={disabled}
            onClick={() => onChange(value.filter((_, i) => i !== index))}
          >
            {t("common.remove")}
          </Button>
        </div>
      ))}
      <div>
        <Button
          type="button"
          variant="outline"
          size="sm"
          disabled={disabled}
          onClick={() => onChange([...value, { volumeId: "", mountPath: "" }])}
        >
          {t("volumes.mounts.add")}
        </Button>
      </div>
    </div>
  );
}
