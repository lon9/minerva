import { describe, expect, test } from "vitest";
import { paginate } from "./paging.js";

describe("paginate", () => {
  test("yields every item across pages and stops when next token is empty", async () => {
    // Arrange
    const seen: string[] = [];
    const pages: Record<string, [number[], string]> = { "": [[1, 2], "a"], a: [[3], "b"], b: [[4], ""] };
    const fetchPage = async (token: string) => {
      seen.push(token);
      return { items: pages[token][0], nextPageToken: pages[token][1] };
    };

    // Act
    const got: number[] = [];
    for await (const n of paginate(fetchPage)) got.push(n);

    // Assert
    expect(got).toEqual([1, 2, 3, 4]);
    expect(seen).toEqual(["", "a", "b"]);
  });

  test("does not fetch the next page once the consumer stops", async () => {
    // Arrange
    let calls = 0;
    const fetchPage = async () => {
      calls++;
      return { items: [1, 2], nextPageToken: "more" };
    };

    // Act
    for await (const _ of paginate(fetchPage)) break;

    // Assert
    expect(calls).toBe(1);
  });

  test("propagates a fetch error after the items already yielded", async () => {
    // Arrange
    let calls = 0;
    const fetchPage = async () => {
      if (++calls === 2) throw new Error("boom");
      return { items: [1], nextPageToken: "n" };
    };

    // Act
    const got: number[] = [];
    const run = async () => {
      for await (const n of paginate(fetchPage)) got.push(n);
    };

    // Assert
    await expect(run()).rejects.toThrow("boom");
    expect(got).toEqual([1]);
    expect(calls).toBe(2);
  });
});
