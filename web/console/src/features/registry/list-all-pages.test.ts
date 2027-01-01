import { describe, expect, it, vi } from "vitest";

import { listAllRepositories, listAllTags } from "./list-all-pages";

describe("registry list helpers", () => {
  it("follows nextPageToken until every repository is read", async () => {
    const listRepositories = vi
      .fn()
      .mockResolvedValueOnce({ repositories: ["a", "b"], nextPageToken: "t1" })
      .mockResolvedValueOnce({ repositories: ["c"], nextPageToken: "" });

    const result = await listAllRepositories({ listRepositories }, "p1");

    expect(result.repositories).toEqual(["a", "b", "c"]);
    expect(listRepositories).toHaveBeenNthCalledWith(2, { projectId: "p1", pageToken: "t1" });
  });

  it("follows nextPageToken until every tag is read", async () => {
    const listTags = vi
      .fn()
      .mockResolvedValueOnce({ tags: ["v1"], nextPageToken: "t1" })
      .mockResolvedValueOnce({ tags: ["v2"], nextPageToken: "" });

    const result = await listAllTags({ listTags }, "p1", "api");

    expect(result.tags).toEqual(["v1", "v2"]);
    expect(listTags).toHaveBeenNthCalledWith(2, { projectId: "p1", repositoryName: "api", pageToken: "t1" });
  });
});
