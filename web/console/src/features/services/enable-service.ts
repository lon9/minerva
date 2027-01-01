import { type ApiClients, ResourcePhase } from "@minerva/api-client";

/** How often the state is asked for, and for how long. */
export const ENABLE_POLL_MS = 1000;
export const ENABLE_TIMEOUT_MS = 60_000;

/**
 * Enables a service and resolves once the server reports it AVAILABLE, that is,
 * once authorization has applied it. The service itself is not called to find
 * out: a refusal would stay cached for a few seconds.
 */
export async function enableServiceAndSettle(
  apiClients: ApiClients,
  projectId: string,
  serviceName: string,
): Promise<void> {
  await apiClients.projectAdmin.enableService({ projectId, serviceName });
  for (let waited = 0; waited < ENABLE_TIMEOUT_MS; waited += ENABLE_POLL_MS) {
    await new Promise((resolve) => setTimeout(resolve, ENABLE_POLL_MS));
    const { enabledServices } = await apiClients.projectAdmin.listEnabledServices({ projectId });
    if (enabledServices.some((s) => s.serviceName === serviceName && s.status?.phase === ResourcePhase.AVAILABLE))
      return;
  }
  throw new Error(`${serviceName} was enabled but is not active yet; check its status on the Services page`);
}
