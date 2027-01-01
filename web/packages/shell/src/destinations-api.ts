import type { Destination, DestinationChannel, Severity } from "@minerva/api-client";
import type { DestinationsApi } from "./notification-destinations";

interface DestinationRef {
  projectId: string;
  destinationId: string;
}

/**
 * The destination RPCs NotificationService (PROJECT) and
 * NotificationPlatformAdminService (PLATFORM) share. Request shapes are
 * declared as what we send, so either generated client is assignable.
 */
export interface DestinationsRpc {
  listDestinations(request: { projectId: string }): Promise<{ destinations: Destination[] }>;
  createDestination(request: {
    projectId: string;
    channel: DestinationChannel;
    name: string;
    webhookUrl: string;
    eventTypePrefixes: string[];
    minSeverity: Severity;
  }): Promise<unknown>;
  updateDestination(
    request: DestinationRef & {
      resource: { etag: string; enabled?: boolean; webhookUrl?: string };
      updateMask: { paths: string[] };
    },
  ): Promise<unknown>;
  deleteDestination(request: DestinationRef): Promise<unknown>;
  testDestination(request: DestinationRef): Promise<{ delivered: boolean; httpStatus: number }>;
}

/**
 * Binds the destinations panel to one of the two services. PROJECT
 * destinations need the project_id; PLATFORM destinations pass "" (ADR-0135).
 */
export function createDestinationsApi(client: DestinationsRpc, projectId: string): DestinationsApi {
  return {
    list: async () => (await client.listDestinations({ projectId })).destinations,
    create: async (input) => {
      await client.createDestination({ projectId, ...input });
    },
    setEnabled: async ({ destinationId, etag }, enabled) => {
      await client.updateDestination({
        projectId,
        destinationId,
        resource: { enabled, etag },
        updateMask: { paths: ["enabled"] },
      });
    },
    replaceWebhookUrl: async ({ destinationId, etag }, webhookUrl) => {
      await client.updateDestination({
        projectId,
        destinationId,
        resource: { webhookUrl, etag },
        updateMask: { paths: ["webhook_url"] },
      });
    },
    remove: async (destinationId) => {
      await client.deleteDestination({ projectId, destinationId });
    },
    test: async (destinationId) => {
      const { delivered, httpStatus } = await client.testDestination({ projectId, destinationId });
      return { delivered, httpStatus };
    },
  };
}
