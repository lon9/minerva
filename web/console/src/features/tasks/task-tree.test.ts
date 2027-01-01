import type { Task } from "@minerva/api-client";
import { describe, expect, it } from "vitest";
import { flattenTaskTree, listDescendants } from "./task-tree";

function task(taskId: string, parentTaskId = ""): Task {
  return { taskId, parentTaskId, description: taskId } as Task;
}

describe("flattenTaskTree", () => {
  it("places each child directly under its parent with a depth", () => {
    const rows = flattenTaskTree([task("c1", "p"), task("other"), task("p"), task("g1", "c1")]);

    expect(rows.map((row) => [row.task.taskId, row.depth])).toEqual([
      ["other", 0],
      ["p", 0],
      ["c1", 1],
      ["g1", 2],
    ]);
  });

  it("treats a task whose parent is not in the list as a root", () => {
    const rows = flattenTaskTree([task("orphan", "gone")]);

    expect(rows).toEqual([{ task: task("orphan", "gone"), depth: 0 }]);
  });

  it("still shows every task of a parent cycle, once, without looping", () => {
    const rows = flattenTaskTree([task("a", "b"), task("b", "a")]);

    expect(rows.map((row) => row.task.taskId).sort()).toEqual(["a", "b"]);
  });
});

describe("listDescendants", () => {
  it("lists children and grandchildren, nearest first, but not siblings or the task itself", () => {
    const tasks = [task("p"), task("c1", "p"), task("c2", "p"), task("g1", "c1"), task("other")];

    expect(listDescendants(tasks, "p").map((t) => t.taskId)).toEqual(["c1", "c2", "g1"]);
    expect(listDescendants(tasks, "c1").map((t) => t.taskId)).toEqual(["g1"]);
    expect(listDescendants(tasks, "other")).toEqual([]);
  });

  it("terminates on a parent cycle", () => {
    expect(listDescendants([task("a", "b"), task("b", "a")], "a").map((t) => t.taskId)).toEqual(["b"]);
  });
});
