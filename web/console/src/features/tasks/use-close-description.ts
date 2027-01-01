import type { Task } from "@minerva/api-client";
import { useTranslation } from "@minerva/i18n";
import { listDescendants } from "./task-tree";

const MAX_NAMES = 5;

// The close confirmation text for a Task: the usual warning, plus the child
// Tasks that close with it (named, up to MAX_NAMES) when it has any.
export function useCloseDescription(tasks: readonly Task[]): (task: Task) => string {
  const { t } = useTranslation();
  return (task) => {
    const warning = t("taskList.closeDescription", { name: task.description });
    const descendants = listDescendants(tasks, task.taskId);
    if (descendants.length === 0) return warning;
    const names = descendants.slice(0, MAX_NAMES).map((child) => child.description || child.taskId);
    const more = descendants.length > MAX_NAMES ? " …" : "";
    return `${warning} ${t("taskList.closeChildren", { count: descendants.length, names: names.join(", ") + more })}`;
  };
}
