import { AiCredentialScope, AiProvider } from "@minerva/api-client";
import { useTranslation } from "@minerva/i18n";

export function useProviderLabel(): (provider: AiProvider) => string {
  const { t } = useTranslation();
  return (provider) =>
    provider === AiProvider.ANTHROPIC ? t("ai.provider.anthropic") : t("ai.provider.openaiCompatible");
}

export function useScopeLabel(): (scope: AiCredentialScope) => string {
  const { t } = useTranslation();
  return (scope) => {
    if (scope === AiCredentialScope.PROJECT) return t("ai.scope.project");
    if (scope === AiCredentialScope.ORGANIZATION) return t("ai.scope.organization");
    return t("ai.scope.operator");
  };
}
