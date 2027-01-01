import type { ApiClients } from "@minerva/api-client";
import { useTranslation } from "@minerva/i18n";
import { Button } from "@minerva/ui";
import React, { useState } from "react";
import { completeMounts, type MountValue } from "../volumes/model";
import { VolumeMountsField } from "../volumes/volume-mounts-field";

interface VolumesEditorProps {
  apiClients: ApiClients;
  projectId: string;
  environmentId: string;
  current: readonly MountValue[];
  disabled: boolean;
  onSave: (mounts: MountValue[]) => void;
}

const sameMounts = (a: readonly MountValue[], b: readonly MountValue[]): boolean =>
  a.length === b.length &&
  a.every((mount, i) => mount.volumeId === b[i]?.volumeId && mount.mountPath === b[i]?.mountPath);

/** Replaces the Application's whole mount list; the server refuses it with canary, blue/green or several replicas. */
export function VolumesEditor({
  apiClients,
  projectId,
  environmentId,
  current,
  disabled,
  onSave,
}: VolumesEditorProps): React.ReactElement {
  const { t } = useTranslation();
  const [draft, setDraft] = useState<MountValue[]>(() => current.map((mount) => ({ ...mount })));
  const mounts = completeMounts(draft);

  return (
    <div className="grid gap-3">
      <VolumeMountsField
        apiClients={apiClients}
        projectId={projectId}
        environmentId={environmentId}
        value={draft}
        onChange={setDraft}
        disabled={disabled}
      />
      <div>
        <Button disabled={disabled || sameMounts(mounts, current)} onClick={() => onSave(mounts)}>
          {t("applications.settings.volumes.save")}
        </Button>
      </div>
    </div>
  );
}
