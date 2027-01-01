import { FunctionAuth, type Function as FunctionResource } from "@minerva/api-client";
import { useTranslation } from "@minerva/i18n";
import type { SelectOption } from "@minerva/ui";

/** The name shown for a function; the name until settings carry one. */
export function displayNameOf(fn: FunctionResource): string {
  return fn.settings?.displayName || fn.name;
}

export function authShortKey(auth: FunctionAuth): string {
  return auth === FunctionAuth.PUBLIC ? "functions.auth.public" : "functions.auth.iam";
}

/** Invocation modes of a function's endpoint; IAM is the default. */
export function useAuthOptions(): readonly SelectOption[] {
  const { t } = useTranslation();
  return [
    { value: String(FunctionAuth.IAM), label: t("functions.authOption.iam") },
    { value: String(FunctionAuth.PUBLIC), label: t("functions.authOption.public") },
  ];
}
