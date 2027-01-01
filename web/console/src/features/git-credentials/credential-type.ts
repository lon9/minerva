import { GitCredentialType } from "@minerva/api-client";
import { useTranslation } from "@minerva/i18n";

const TYPE_KEYS: Record<number, string> = {
  [GitCredentialType.HTTPS_TOKEN]: "httpsToken",
  [GitCredentialType.SSH_KEY]: "sshKey",
  [GitCredentialType.GITHUB_APP]: "githubApp",
};

/** The display name of a credential type, localized. */
export function useCredentialTypeLabel(): (type: GitCredentialType) => string {
  const { t } = useTranslation();
  return (type) => t(`gitCredentials.type.${TYPE_KEYS[type] ?? "unknown"}`);
}
