import type { Task } from "@minerva/api-client";

export interface TaskTreeRow {
  readonly task: Task;
  /** 0 for a root; one more for each ancestor shown above it. */
  readonly depth: number;
}

function childrenByParent(tasks: readonly Task[]): ReadonlyMap<string, readonly Task[]> {
  const map = new Map<string, Task[]>();
  for (const task of tasks) {
    map.set(task.parentTaskId, [...(map.get(task.parentTaskId) ?? []), task]);
  }
  return map;
}

// Orders Tasks so each child follows its parent (ADR-0157). A Task whose parent
// is not in `tasks` (for example a parent already deleted) is a root. Tasks
// left over by a parent cycle, which the server does not create, are appended
// as roots so none is hidden.
export function flattenTaskTree(tasks: readonly Task[]): readonly TaskTreeRow[] {
  const ids = new Set(tasks.map((task) => task.taskId));
  const children = childrenByParent(tasks);
  const rows: TaskTreeRow[] = [];
  const seen = new Set<string>();

  const visit = (task: Task, depth: number): void => {
    if (seen.has(task.taskId)) return;
    seen.add(task.taskId);
    rows.push({ task, depth });
    for (const child of children.get(task.taskId) ?? []) visit(child, depth + 1);
  };

  for (const task of tasks) {
    if (task.parentTaskId === "" || !ids.has(task.parentTaskId)) visit(task, 0);
  }
  for (const task of tasks) visit(task, 0);
  return rows;
}

// The Tasks that closing `taskId` closes with it: all its descendants, nearest first.
export function listDescendants(tasks: readonly Task[], taskId: string): readonly Task[] {
  const children = childrenByParent(tasks);
  const seen = new Set<string>([taskId]);
  const found: Task[] = [];
  let level = children.get(taskId) ?? [];
  while (level.length > 0) {
    const next: Task[] = [];
    for (const task of level) {
      if (seen.has(task.taskId)) continue;
      seen.add(task.taskId);
      found.push(task);
      next.push(...(children.get(task.taskId) ?? []));
    }
    level = next;
  }
  return found;
}
