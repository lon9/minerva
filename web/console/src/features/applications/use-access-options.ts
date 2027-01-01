import { ApplicationAuth } from "@minerva/api-client";
import { useTranslation } from "@minerva/i18n";
import type { SelectOption } from "@minerva/ui";

/** Access modes of a web application's public endpoint (ADR-0122); IAM is the default. */
export function useAccessOptions(): readonly SelectOption[] {
  const { t } = useTranslation();
  return [
    { value: String(ApplicationAuth.IAM), label: t("applications.access.iam") },
    { value: String(ApplicationAuth.PUBLIC), label: t("applications.access.public") },
  ];
}

export function accessShortKey(auth: ApplicationAuth): string {
  return auth === ApplicationAuth.PUBLIC ? "applications.accessShort.public" : "applications.accessShort.iam";
}
