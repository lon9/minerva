import { ResourcePhase, type Task } from "@minerva/api-client";

// The i18n suffix of `taskList.status.*` for a Task.
export function taskStatusKey(task: Task): string {
  switch (task.status?.phase) {
    case ResourcePhase.AVAILABLE:
      return "open";
    case ResourcePhase.DELETING:
      return task.status.reason === "DeletionBlocked" ? "blocked" : "closing";
    case ResourcePhase.DELETED:
      return "closed";
    default:
      return "unknown";
  }
}
