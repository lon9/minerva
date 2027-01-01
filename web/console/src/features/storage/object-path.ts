/** Bucket names are single path segments. */
export function bucketPath(bucket: string): string {
  return encodeURIComponent(bucket);
}

/**
 * Folder prefixes contain slashes (`docs/2026/`), so each segment is encoded but
 * the slashes stay path separators. The root is the empty string.
 */
export function prefixPath(prefix: string): string {
  return prefix
    .split("/")
    .filter((part) => part !== "")
    .map(encodeURIComponent)
    .join("/");
}

/** The route below `storage/:bucket` that browses `prefix`. */
export function bucketFolderPath(bucket: string, prefix: string): string {
  const folder = prefixPath(prefix);
  return folder === "" ? bucketPath(bucket) : `${bucketPath(bucket)}/${folder}`;
}

/** The S3 prefix named by the splat below `storage/:bucket` ("a/b" becomes "a/b/"; empty is the root). */
export function prefixFromSplat(splat: string | undefined): string {
  const parts = (splat ?? "").split("/").filter((part) => part !== "");
  return parts.length === 0 ? "" : `${parts.join("/")}/`;
}
