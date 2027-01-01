/**
 * The registry list RPCs are paginated (IMP-29), but the repository and tag
 * screens show the whole list in a client-side table; these read every page.
 */
async function readAll(
  fetchPage: (pageToken: string) => Promise<{ names: readonly string[]; next: string }>,
): Promise<string[]> {
  const all: string[] = [];
  let token = "";
  do {
    const page = await fetchPage(token);
    all.push(...page.names);
    token = page.next;
  } while (token);
  return all;
}

export async function listAllRepositories(
  client: {
    listRepositories: (req: {
      projectId: string;
      pageToken?: string;
    }) => Promise<{ repositories: readonly string[]; nextPageToken: string }>;
  },
  projectId: string,
): Promise<{ repositories: string[] }> {
  const repositories = await readAll(async (pageToken) => {
    const resp = await client.listRepositories(pageToken === "" ? { projectId } : { projectId, pageToken });
    return { names: resp.repositories, next: resp.nextPageToken };
  });
  return { repositories };
}

export async function listAllTags(
  client: {
    listTags: (req: {
      projectId: string;
      repositoryName: string;
      pageToken?: string;
    }) => Promise<{ tags: readonly string[]; nextPageToken: string }>;
  },
  projectId: string,
  repository: string,
): Promise<{ tags: string[] }> {
  const tags = await readAll(async (pageToken) => {
    const resp = await client.listTags(
      pageToken === ""
        ? { projectId, repositoryName: repository }
        : { projectId, repositoryName: repository, pageToken },
    );
    return { names: resp.tags, next: resp.nextPageToken };
  });
  return { tags };
}
