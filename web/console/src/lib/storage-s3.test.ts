import { DeleteObjectCommand, GetObjectCommand, ListObjectsV2Command } from "@aws-sdk/client-s3";
import { describe, expect, it, vi } from "vitest";
import { type Access, BucketObjectStore, type StorageCredentials } from "./storage-s3";

const NOW = Date.parse("2026-10-07T00:00:00Z");

function credentials(overrides: Partial<StorageCredentials> = {}): StorageCredentials {
  return {
    accessKeyId: "AK",
    secretAccessKey: "SK",
    sessionToken: "ST",
    expiration: new Date(NOW + 15 * 60_000),
    physicalBucket: "bkt-1",
    endpoint: "https://s3.example.com",
    ...overrides,
  };
}

function setup(creds: StorageCredentials = credentials()) {
  const send = vi.fn();
  const fetchCredentials = vi.fn(async (_access: Access) => creds);
  const createClient = vi.fn((_c: StorageCredentials) => ({ send }) as never);
  const presign = vi.fn(async () => "https://s3.example.com/signed");
  const upload = vi.fn(async () => undefined);
  let now = NOW;
  const store = new BucketObjectStore({
    fetchCredentials,
    createClient,
    presign,
    upload,
    now: () => now,
  });
  return {
    store,
    send,
    fetchCredentials,
    createClient,
    presign,
    upload,
    advance: (ms: number) => {
      now += ms;
    },
  };
}

describe("BucketObjectStore", () => {
  it("lists one directory level using read credentials on the physical bucket", async () => {
    const { store, send, fetchCredentials } = setup();
    send.mockResolvedValue({
      CommonPrefixes: [{ Prefix: "a/" }],
      Contents: [{ Key: "top.txt", Size: 3, LastModified: new Date(NOW) }],
      NextContinuationToken: "next",
    });

    const page = await store.list("", undefined);

    expect(fetchCredentials).toHaveBeenCalledWith("read");
    const command = send.mock.calls[0][0] as ListObjectsV2Command;
    expect(command).toBeInstanceOf(ListObjectsV2Command);
    expect(command.input).toMatchObject({ Bucket: "bkt-1", Prefix: "", Delimiter: "/" });
    expect(page).toEqual({
      folders: ["a/"],
      objects: [{ key: "top.txt", size: 3, lastModified: new Date(NOW) }],
      nextToken: "next",
    });
  });

  it("does not list the folder placeholder object itself", async () => {
    const { store, send } = setup();
    send.mockResolvedValue({
      Contents: [
        { Key: "a/", Size: 0 },
        { Key: "a/b.txt", Size: 5 },
      ],
    });

    const page = await store.list("a/", undefined);

    expect(page.objects.map((o) => o.key)).toEqual(["a/b.txt"]);
  });

  it("passes the continuation token to fetch the next page", async () => {
    const { store, send } = setup();
    send.mockResolvedValue({});

    await store.list("a/", "tok");

    expect((send.mock.calls[0][0] as ListObjectsV2Command).input.ContinuationToken).toBe("tok");
  });

  it("reuses unexpired credentials and refetches once they are about to expire", async () => {
    const { store, send, fetchCredentials, advance } = setup();
    send.mockResolvedValue({});

    await store.list("", undefined);
    await store.list("", undefined);
    expect(fetchCredentials).toHaveBeenCalledTimes(1);

    advance(14 * 60_000 + 30_000);
    await store.list("", undefined);
    expect(fetchCredentials).toHaveBeenCalledTimes(2);
  });

  it("asks for each access separately and never requests more than the action needs", async () => {
    const { store, send, fetchCredentials, upload } = setup();
    send.mockResolvedValue({});

    await store.upload("x.txt", new File(["x"], "x.txt"), () => undefined);
    await store.remove("x.txt");

    expect(fetchCredentials.mock.calls.map((c) => c[0])).toEqual(["write", "delete"]);
    expect(upload).toHaveBeenCalledTimes(1);
  });

  it("does not cache a failed credential request", async () => {
    const { store, send, fetchCredentials } = setup();
    send.mockResolvedValue({});
    fetchCredentials.mockRejectedValueOnce(new Error("denied"));

    await expect(store.list("", undefined)).rejects.toThrow("denied");
    await store.list("", undefined);

    expect(fetchCredentials).toHaveBeenCalledTimes(2);
  });

  it("signs a short-lived download URL that forces an attachment", async () => {
    const { store, presign } = setup();

    const url = await store.downloadUrl("dir/report 1.pdf");

    expect(url).toBe("https://s3.example.com/signed");
    const [, command, options] = presign.mock.calls[0] as unknown as [unknown, GetObjectCommand, { expiresIn: number }];
    expect(command).toBeInstanceOf(GetObjectCommand);
    expect(command.input).toMatchObject({
      Bucket: "bkt-1",
      Key: "dir/report 1.pdf",
      ResponseContentDisposition: expect.stringMatching(/^attachment;/),
    });
    expect(options.expiresIn).toBeLessThanOrEqual(60);
  });

  it("names the file in the attachment header without letting the key inject header syntax", async () => {
    const { store, presign } = setup();

    await store.downloadUrl('a/we"ird\r\nname.txt');

    const command = (presign.mock.calls[0] as unknown as [unknown, GetObjectCommand])[1];
    const disposition = command.input.ResponseContentDisposition ?? "";
    expect(disposition).not.toMatch(/[\r\n]/);
    expect(disposition.match(/"/g)?.length ?? 0).toBeLessThanOrEqual(2);
  });

  it("keeps a trailing backslash or apostrophe in the key from breaking the header syntax", async () => {
    const { store, presign } = setup();

    await store.downloadUrl("dir/it's (1)*\\");

    const command = (presign.mock.calls[0] as unknown as [unknown, GetObjectCommand])[1];
    const disposition = command.input.ResponseContentDisposition ?? "";
    const quoted = /filename="([^"]*)"/.exec(disposition)?.[1] ?? "";
    expect(quoted).not.toContain("\\");
    const extended = /filename\*=UTF-8''(\S+)$/.exec(disposition)?.[1] ?? "";
    expect(extended).not.toMatch(/['()*\\]/);
    expect(decodeURIComponent(extended)).toBe("it's (1)*\\");
  });

  it("asks for credentials once when calls overlap", async () => {
    const { store, send, fetchCredentials } = setup();
    send.mockResolvedValue({});

    await Promise.all([store.list("", undefined), store.list("a/", undefined)]);

    expect(fetchCredentials).toHaveBeenCalledTimes(1);
  });

  it("does not let one failed request discard another's pending credentials", async () => {
    const { store, send, fetchCredentials } = setup();
    send.mockResolvedValue({});
    let failFirst: (e: Error) => void = () => undefined;
    fetchCredentials.mockImplementationOnce(
      () =>
        new Promise((_, reject) => {
          failFirst = reject;
        }),
    );

    const first = store.list("", undefined).catch(() => "failed");
    await Promise.resolve();
    failFirst(new Error("denied"));
    await first;
    await store.list("", undefined);
    await store.list("", undefined);

    expect(fetchCredentials).toHaveBeenCalledTimes(2);
  });

  it("uploads under the given key with write credentials and reports progress", async () => {
    const { store, upload } = setup();
    const file = new File(["hello"], "hello.txt", { type: "text/plain" });
    const onProgress = vi.fn();
    upload.mockImplementation(async (_client, params, progress) => {
      expect(params).toMatchObject({ Bucket: "bkt-1", Key: "docs/hello.txt", ContentType: "text/plain" });
      progress(5, 5);
    });

    await store.upload("docs/hello.txt", file, onProgress);

    expect(onProgress).toHaveBeenCalledWith(5, 5);
  });

  it("deletes without a version id, so versioning keeps the data behind a delete marker", async () => {
    const { store, send, fetchCredentials } = setup();
    send.mockResolvedValue({});

    await store.remove("docs/hello.txt");

    expect(fetchCredentials).toHaveBeenCalledWith("delete");
    const command = send.mock.calls[0][0] as DeleteObjectCommand;
    expect(command).toBeInstanceOf(DeleteObjectCommand);
    expect(command.input).toEqual({ Bucket: "bkt-1", Key: "docs/hello.txt" });
  });

  it("fails clearly when the server has no public S3 endpoint configured", async () => {
    const { store } = setup(credentials({ endpoint: "" }));

    await expect(store.list("", undefined)).rejects.toThrow(/endpoint/i);
  });
});
