import type { KVStore } from "@minerva/api-client";
import { useTranslation } from "@minerva/i18n";
import { StatusBadge } from "@minerva/ui";
import React from "react";
import { phaseTone } from "../../lib/resource-status";
import { phaseKey } from "./model";

export function KVStatusBadge({ store }: { store: KVStore }): React.ReactElement {
  const { t } = useTranslation();
  return (
    <StatusBadge tone={phaseTone(store.status)}>{t(phaseKey(store.status?.phase, store.status?.reason))}</StatusBadge>
  );
}
