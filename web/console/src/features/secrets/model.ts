import { type ApiClients, type Secret, SecretVersionState } from "@minerva/api-client";

export const SECRETS_KEY = "secrets";
export const VERSIONS_KEY = "secret-versions";
const MAX_PAGES = 100;

/** Every secret of the Project; a Project holds at most 1,000. */
export async function listAllSecrets(
  apiClients: ApiClients,
  projectId: string,
  showDeleted: boolean,
): Promise<Secret[]> {
  const all: Secret[] = [];
  let pageToken = "";
  // The cap only stops a server that keeps returning a token.
  for (let pages = 0; pages === 0 || (pageToken !== "" && pages < MAX_PAGES); pages++) {
    const page = await apiClients.secretAdmin.listSecrets({ projectId, showDeleted, pageToken });
    all.push(...page.secrets);
    pageToken = page.nextPageToken ?? "";
  }
  return all;
}

export function stateKey(state: SecretVersionState): "enabled" | "disabled" | "destroyed" {
  if (state === SecretVersionState.ENABLED) return "enabled";
  if (state === SecretVersionState.DISABLED) return "disabled";
  return "destroyed";
}
