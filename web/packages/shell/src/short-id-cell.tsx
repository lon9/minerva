import { useTranslation } from "@minerva/i18n";
import { IdCell } from "@minerva/ui";
import React from "react";

// Shortened id with copy, for ids that are secondary information (Build,
// Release, audit target). Lists whose id column is the point keep the full id.
export function ShortIdCell({ id }: { id: string }): React.ReactElement {
  const { t } = useTranslation();
  return <IdCell id={id} copyLabel={t("common.copyId")} copiedLabel={t("common.copied")} />;
}
