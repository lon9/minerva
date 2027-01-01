import {
  DeleteObjectCommand,
  GetObjectCommand,
  ListObjectsV2Command,
  type PutObjectCommandInput,
  S3Client,
} from "@aws-sdk/client-s3";
import { Upload } from "@aws-sdk/lib-storage";
import { getSignedUrl } from "@aws-sdk/s3-request-presigner";

// The Console is an S3 client like the CLI and SDK (ADR-0101): it asks the
// Storage Service for STS session credentials limited to one Bucket and one
// access, then talks to SeaweedFS directly. Credentials live in memory only
// (never localStorage) and are requested per access, so a page that is only
// browsing never holds write or delete rights.

export type Access = "read" | "write" | "delete";

export interface StorageCredentials {
  accessKeyId: string;
  secretAccessKey: string;
  sessionToken: string;
  expiration: Date;
  physicalBucket: string;
  endpoint: string;
}

export interface ObjectEntry {
  key: string;
  size: number;
  lastModified?: Date;
}

export interface ObjectPage {
  folders: string[];
  objects: ObjectEntry[];
  nextToken?: string;
}

export type ProgressHandler = (loaded: number, total: number) => void;

type Presign = (client: S3Client, command: GetObjectCommand, options: { expiresIn: number }) => Promise<string>;
type UploadFn = (client: S3Client, params: PutObjectCommandInput, onProgress: ProgressHandler) => Promise<void>;

export interface BucketObjectStoreDeps {
  fetchCredentials: (access: Access) => Promise<StorageCredentials>;
  createClient?: (credentials: StorageCredentials) => S3Client;
  presign?: Presign;
  upload?: UploadFn;
  now?: () => number;
}

// Refetch this long before expiry so a request never starts with credentials
// that lapse mid-flight.
const EXPIRY_MARGIN_MS = 60_000;
// A download link only has to survive the browser starting the navigation.
const DOWNLOAD_URL_TTL_SECONDS = 60;
// SeaweedFS ignores the region, but the SigV4 signer needs one.
const REGION = "us-east-1";

function defaultCreateClient(credentials: StorageCredentials): S3Client {
  return new S3Client({
    region: REGION,
    endpoint: credentials.endpoint,
    forcePathStyle: true,
    credentials: {
      accessKeyId: credentials.accessKeyId,
      secretAccessKey: credentials.secretAccessKey,
      sessionToken: credentials.sessionToken,
      expiration: credentials.expiration,
    },
    // Fewer x-amz-checksum-* headers means fewer headers the browser's CORS
    // preflight has to clear.
    requestChecksumCalculation: "WHEN_REQUIRED",
    responseChecksumValidation: "WHEN_REQUIRED",
  });
}

const defaultUpload: UploadFn = async (client, params, onProgress) => {
  const upload = new Upload({ client, params });
  upload.on("httpUploadProgress", (p) => onProgress(p.loaded ?? 0, p.total ?? 0));
  await upload.done();
};

// contentDisposition forces a download and keeps the object key (which anyone
// with write access chooses) from injecting header syntax.
function contentDisposition(key: string): string {
  const name = key.slice(key.lastIndexOf("/") + 1) || "download";
  const ascii = name.replace(/[^\x20-\x7e]|["\\;%]/g, "_");
  // encodeURIComponent leaves ' ( ) * alone, but RFC 5987 does not allow them in
  // the extended value and ' is its delimiter.
  const extended = encodeURIComponent(name).replace(/['()*]/g, (c) => `%${c.charCodeAt(0).toString(16).toUpperCase()}`);
  return `attachment; filename="${ascii}"; filename*=UTF-8''${extended}`;
}

interface Session {
  credentials: StorageCredentials;
  client: S3Client;
}

export class BucketObjectStore {
  private readonly sessions = new Map<Access, Promise<Session>>();
  private readonly fetchCredentials: BucketObjectStoreDeps["fetchCredentials"];
  private readonly createClient: NonNullable<BucketObjectStoreDeps["createClient"]>;
  private readonly presign: Presign;
  private readonly uploadFn: UploadFn;
  private readonly now: () => number;

  constructor(deps: BucketObjectStoreDeps) {
    this.fetchCredentials = deps.fetchCredentials;
    this.createClient = deps.createClient ?? defaultCreateClient;
    this.presign = deps.presign ?? (getSignedUrl as unknown as Presign);
    this.uploadFn = deps.upload ?? defaultUpload;
    this.now = deps.now ?? Date.now;
  }

  async list(prefix: string, continuationToken: string | undefined): Promise<ObjectPage> {
    const { client, credentials } = await this.session("read");
    const out = await client.send(
      new ListObjectsV2Command({
        Bucket: credentials.physicalBucket,
        Prefix: prefix,
        Delimiter: "/",
        ContinuationToken: continuationToken,
      }),
    );
    return {
      folders: (out.CommonPrefixes ?? []).flatMap((p) => (p.Prefix ? [p.Prefix] : [])),
      // The key equal to the prefix is a folder placeholder, not content.
      objects: (out.Contents ?? [])
        .filter((o) => o.Key !== undefined && o.Key !== prefix)
        .map((o) => ({ key: o.Key as string, size: o.Size ?? 0, lastModified: o.LastModified })),
      nextToken: out.NextContinuationToken,
    };
  }

  async downloadUrl(key: string): Promise<string> {
    const { client, credentials } = await this.session("read");
    return await this.presign(
      client,
      new GetObjectCommand({
        Bucket: credentials.physicalBucket,
        Key: key,
        ResponseContentDisposition: contentDisposition(key),
      }),
      { expiresIn: DOWNLOAD_URL_TTL_SECONDS },
    );
  }

  async upload(key: string, file: File, onProgress: ProgressHandler): Promise<void> {
    const { client, credentials } = await this.session("write");
    await this.uploadFn(
      client,
      { Bucket: credentials.physicalBucket, Key: key, Body: file, ContentType: file.type || undefined },
      onProgress,
    );
  }

  // remove issues a plain DeleteObject: on a versioned bucket that only adds a
  // delete marker, so the data stays recoverable. Permanent removal of a
  // version is deliberately not offered here.
  async remove(key: string): Promise<void> {
    const { client, credentials } = await this.session("delete");
    await client.send(new DeleteObjectCommand({ Bucket: credentials.physicalBucket, Key: key }));
  }

  private async session(access: Access): Promise<Session> {
    const cached = this.sessions.get(access);
    if (cached) {
      const session = await cached.catch(() => undefined);
      if (session && session.credentials.expiration.getTime() - this.now() > EXPIRY_MARGIN_MS) {
        return session;
      }
    }
    const pending = this.open(access);
    this.sessions.set(access, pending);
    try {
      return await pending;
    } catch (err) {
      // Never keep a failed request: the next call must ask again. Only drop our
      // own entry; a later call may already have stored a newer pending request.
      if (this.sessions.get(access) === pending) this.sessions.delete(access);
      throw err;
    }
  }

  private async open(access: Access): Promise<Session> {
    const credentials = await this.fetchCredentials(access);
    if (credentials.endpoint === "") {
      throw new Error("The Storage Service has no public S3 endpoint configured (STORAGE_ADMIN_PUBLIC_S3_ENDPOINT)");
    }
    return { credentials, client: this.createClient(credentials) };
  }
}
