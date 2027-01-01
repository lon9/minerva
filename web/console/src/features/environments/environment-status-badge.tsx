import { ResourcePhase, type ResourceStatus } from "@minerva/api-client";
import { useTranslation } from "@minerva/i18n";
import { StatusBadge } from "@minerva/ui";
import React from "react";
import { phaseTone } from "../../lib/resource-status";

function phaseKey(status: ResourceStatus | undefined): string {
  switch (status?.phase) {
    case ResourcePhase.AVAILABLE:
      return "available";
    case ResourcePhase.IN_PROGRESS:
      return "provisioning";
    case ResourcePhase.FAILED:
      return "failed";
    case ResourcePhase.DELETING:
      return "deleting";
    default:
      // No status: the cluster could not be reached, or the field is not served.
      return "unknown";
  }
}

export function EnvironmentStatusBadge({ status }: { status: ResourceStatus | undefined }): React.ReactElement {
  const { t } = useTranslation();
  return <StatusBadge tone={phaseTone(status)}>{t(`environmentList.phase.${phaseKey(status)}`)}</StatusBadge>;
}
