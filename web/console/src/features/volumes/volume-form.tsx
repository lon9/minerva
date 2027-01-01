import { type ApiClients, getErrorMessage, type Volume, VolumeAccessMode } from "@minerva/api-client";
import { useTranslation } from "@minerva/i18n";
import { Button, DialogHeader, DialogTitle, FormField, Input, Select, Switch } from "@minerva/ui";
import { useMutation } from "@tanstack/react-query";
import React, { useState } from "react";
import { retryOnUnavailable } from "../../lib/retry-on-unavailable";
import { MAX_ENVIRONMENT_VOLUME_GB, MAX_VOLUME_SIZE_GB, validateVolumeSize } from "./model";

// The first CreateVolume in an Environment answers UNAVAILABLE until its Namespace exists.
const CREATE_RETRY = { attempts: 8, delayMs: 250 };
const DEFAULT_SIZE_GB = "1";

interface VolumeFormProps {
  apiClients: ApiClients;
  projectId: string;
  environmentId: string;
  /** The Volume being edited; omitted when creating. */
  volume?: Volume;
  onDone: (volume: Volume) => void;
  onCancel: () => void;
}

/** Creates a Volume, or edits one: only size (growing), display name and deletion protection can change. */
export function VolumeForm({
  apiClients,
  projectId,
  environmentId,
  volume,
  onDone,
  onCancel,
}: VolumeFormProps): React.ReactElement {
  const { t } = useTranslation();
  const [name, setName] = useState("");
  const [displayName, setDisplayName] = useState(volume?.displayName ?? "");
  const [size, setSize] = useState(volume ? String(volume.sizeGb) : DEFAULT_SIZE_GB);
  const [protectedFromDelete, setProtectedFromDelete] = useState(volume?.deletionProtection ?? true);
  const [accessMode, setAccessMode] = useState(VolumeAccessMode.READ_WRITE_ONCE);
  const [error, setError] = useState("");

  const mutation = useMutation({
    mutationFn: async () => {
      const parsed = validateVolumeSize(size, volume?.sizeGb ?? 0);
      if (!parsed.ok) throw new Error(t(`volumes.form.size.${parsed.reason}`, { max: MAX_VOLUME_SIZE_GB }));
      if (!volume) {
        return await retryOnUnavailable(
          async () =>
            await apiClients.volumeAdmin.createVolume({
              projectId,
              environmentId,
              name,
              displayName: displayName.trim(),
              sizeGb: parsed.sizeGb,
              deletionProtection: protectedFromDelete,
              accessMode,
            }),
          CREATE_RETRY,
        );
      }
      return await apiClients.volumeAdmin.updateVolume({
        projectId,
        environmentId,
        volumeId: volume.volumeId,
        // The etag read with the list makes a concurrent change fail with ABORTED instead of being overwritten.
        resource: {
          ...volume,
          displayName: displayName.trim(),
          sizeGb: parsed.sizeGb,
          deletionProtection: protectedFromDelete,
        },
        updateMask: { paths: ["displayName", "sizeGb", "deletionProtection"] },
      });
    },
    onSuccess: onDone,
    onError: (err) => setError(getErrorMessage(err, t(volume ? "volumes.saveFailed" : "volumes.createFailed"))),
  });

  const canSubmit = (volume !== undefined || name !== "") && size.trim() !== "";

  return (
    <form
      className="grid gap-4"
      onSubmit={(event) => {
        event.preventDefault();
        setError("");
        mutation.mutate();
      }}
    >
      <DialogHeader>
        <DialogTitle>{volume ? t("volumes.edit") : t("volumes.create")}</DialogTitle>
      </DialogHeader>
      <p className="text-sm text-muted-foreground">{t("volumes.noBackup")}</p>
      {error && (
        <p role="alert" className="text-sm text-destructive">
          {error}
        </p>
      )}
      {!volume && (
        <FormField label={t("volumes.form.name")} hint={t("volumes.form.nameHint")}>
          {(controlProps) => (
            <Input
              {...controlProps}
              value={name}
              maxLength={40}
              autoComplete="off"
              onChange={(e) => setName(e.target.value)}
            />
          )}
        </FormField>
      )}
      <FormField label={t("volumes.form.displayName")}>
        {(controlProps) => (
          <Input
            {...controlProps}
            value={displayName}
            maxLength={128}
            autoComplete="off"
            onChange={(e) => setDisplayName(e.target.value)}
          />
        )}
      </FormField>
      <FormField
        label={t("volumes.form.sizeGb")}
        hint={t(volume ? "volumes.form.sizeHintGrow" : "volumes.form.sizeHint", {
          max: MAX_VOLUME_SIZE_GB,
          total: MAX_ENVIRONMENT_VOLUME_GB,
        })}
      >
        {(controlProps) => (
          <Input {...controlProps} type="number" value={size} onChange={(e) => setSize(e.target.value)} />
        )}
      </FormField>
      {!volume && (
        <FormField label={t("volumes.form.accessMode")} hint={t("volumes.form.accessModeHint")}>
          {(controlProps) => (
            <Select
              {...controlProps}
              options={[
                { value: String(VolumeAccessMode.READ_WRITE_ONCE), label: t("volumes.accessMode.rwo") },
                { value: String(VolumeAccessMode.READ_WRITE_MANY), label: t("volumes.accessMode.rwxOption") },
              ]}
              value={String(accessMode)}
              onValueChange={(v) => setAccessMode(Number(v))}
            />
          )}
        </FormField>
      )}
      {!volume && accessMode === VolumeAccessMode.READ_WRITE_MANY && (
        <p className="text-sm text-muted-foreground">{t("volumes.form.rwxWarning")}</p>
      )}
      <FormField label={t("volumes.form.deletionProtection")} hint={t("volumes.form.deletionProtectionHint")}>
        {(controlProps) => (
          <Switch {...controlProps} checked={protectedFromDelete} onCheckedChange={setProtectedFromDelete} />
        )}
      </FormField>
      <div className="flex justify-end gap-2">
        <Button type="button" variant="outline" onClick={onCancel}>
          {t("common.cancel")}
        </Button>
        <Button type="submit" disabled={!canSubmit || mutation.isPending}>
          {volume ? t("common.save") : t("common.create")}
        </Button>
      </div>
    </form>
  );
}
