import { type ApiClients, DataAccess } from "@minerva/api-client";
import type { Access, StorageCredentials } from "../../lib/storage-s3";

const WIRE_ACCESS: Record<Access, DataAccess> = {
  read: DataAccess.READ,
  write: DataAccess.WRITE,
  delete: DataAccess.DELETE,
};

// credentialFetcher asks the Storage Service for credentials limited to one
// access on one bucket. Each access is requested separately so the Console
// only ever holds the rights the current action needs.
export function credentialFetcher(
  apiClients: ApiClients,
  projectId: string,
  bucketName: string,
): (access: Access) => Promise<StorageCredentials> {
  return async (access) => {
    const response = await apiClients.storageAdmin.getStorageCredentials({
      projectId,
      bucketName,
      accesses: [WIRE_ACCESS[access]],
    });
    if (!response.expireTime) {
      throw new Error("The Storage Service returned credentials without an expiration");
    }
    return {
      accessKeyId: response.accessKeyId,
      secretAccessKey: response.secretAccessKey,
      sessionToken: response.sessionToken,
      expiration: new Date(Number(response.expireTime.seconds) * 1000),
      physicalBucket: response.physicalBucket,
      endpoint: response.s3Endpoint,
    };
  };
}
