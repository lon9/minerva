/** Repository names contain slashes (`team/web`), so each segment is encoded but the slashes stay path separators. */
export function repositoryPath(repository: string): string {
  return repository.split("/").map(encodeURIComponent).join("/");
}
