# Verifying your audit log archive

When archiving is enabled for a Project, the audit log writes batches of events into a Storage
Bucket of that Project. Each batch comes with a signed **manifest**. You can check what was
exported against the platform's published keys, using only a local copy of your bucket.

## What is in the bucket

```
audit/2026/10/<run>-0001.ndjson          events, one JSON object per line
audit/2026/10/<run>-manifest.json        what the run exported
audit/2026/10/<run>-manifest.json.sig    detached Ed25519 signature over the manifest bytes
audit/keys/<key_id>.pem                  a copy of the signing public key
```

A manifest lists each data object with its SHA-256 and event count, the `recorded_at` range it
covers, and the SHA-256 of the previous manifest. The manifests therefore form a chain.

## Verify

1. Get the keys from the platform, not from the bucket:

   ```sh
   minerva audit archive-keys --project my-project --pem > keys.pem
   ```

2. Copy the bucket to a local directory, for example with any S3-compatible sync tool.

3. Verify:

   ```sh
   minerva audit verify-archive --dir ./bucket-copy --keys keys.pem
   ```

   `OK: 12 manifests, 48210 events verified` means every manifest is signed by a key in `keys.pem`,
   none was removed from the middle or reordered, no time range was skipped, and every data
   object matches its recorded SHA-256. The command needs no connection to the platform.

A copy of the public key inside the bucket is **never** trusted for verification. If the bucket holds
a key the platform did not publish to you, the command warns about it.

## Reading the output

- `note: ... is not part of the chain`: a run wrote its manifest and then failed before it was
  recorded, so the retry linked around it, or a manifest has no `.sig` yet. It vouches for nothing.
  The data objects of such a run are left in the bucket and can be ignored.
- A failure names the first manifest that does not check out: unknown signing key, bad signature,
  broken link, a gap in time, a missing or changed object, or an event count that does not add up.

## What this does not protect against

- **Batches dropped from the end.** The chain proves what is there is intact and in order. If the
  newest manifests are removed, or were never written, the rest still verifies. Compare the newest
  `watermark` with the time you expect.
- **Events that were not exported yet.** Only exported events can be verified. Recent events live in
  the platform's audit store until the next run.
- **The platform operator.** The platform signs the manifests, so an operator holding the signing key
  could forge a future batch. Exported history is protected only as far as the bucket's own
  protections go; keep versioning on. The platform warns when you enable archiving on a bucket without it.
- **Row deletion by the pruning credential.** The credential that drops expired data can also delete
  individual rows from the platform's audit store. It is held only by the pruning job. Your exported
  copy is not affected, which is the reason to archive.
- **A bucket change.** After you change the archive bucket, a new chain starts in the new bucket; its
  first manifest records the old bucket and the hash of that bucket's last manifest. Verify each
  bucket on its own.
