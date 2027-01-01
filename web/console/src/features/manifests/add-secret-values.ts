import { Code, ConnectError } from "@connectrpc/connect";
import type { ApiClients, MissingSecret } from "@minerva/api-client";

async function findSecretId(apiClients: ApiClients, projectId: string, name: string): Promise<string> {
  const { secrets } = await apiClients.secretAdmin.listSecrets({ projectId, name });
  const found = secrets.find((s) => s.name === name);
  if (!found) throw new Error(`secret ${name} not found`);
  return found.secretId;
}

/** `marker` is the label apply itself puts on what it creates, so `apply --prune` leaves it alone. */
async function ensureSecret(
  apiClients: ApiClients,
  projectId: string,
  secret: MissingSecret,
  marker: string,
): Promise<string> {
  if (secret.exists) return findSecretId(apiClients, projectId, secret.name);
  try {
    const created = await apiClients.secretAdmin.createSecret({
      projectId,
      name: secret.name,
      description: secret.description,
      labels: { "paas.dev/managed-by": marker },
    });
    return created.secretId;
  } catch (error) {
    // Created since the review, for example by an earlier attempt.
    if (ConnectError.from(error).code !== Code.AlreadyExists) throw error;
    return findSecretId(apiClients, projectId, secret.name);
  }
}

/** Another value was added between the review and this one, so the manifest would read that one. */
export class SecretVersionTakenError extends Error {
  constructor(
    readonly secretName: string,
    readonly expected: number,
    readonly actual: number,
  ) {
    super(`secret ${secretName}: expected version ${expected}, got ${actual}`);
  }
}

/** Gives each missing Secret its value. The values go to the Secret service only. */
export async function addSecretValues(
  apiClients: ApiClients,
  projectId: string,
  secrets: readonly MissingSecret[],
  values: Record<string, string>,
  marker: string,
): Promise<void> {
  for (const secret of secrets) {
    const secretId = await ensureSecret(apiClients, projectId, secret, marker);
    const data = new TextEncoder().encode(values[secret.name]);
    const added = await apiClients.secretAdmin.addSecretVersion({ projectId, secretId, data });
    if (added.version !== secret.version) {
      throw new SecretVersionTakenError(secret.name, secret.version, added.version);
    }
  }
}
