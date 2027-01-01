import { useCallback, useState } from "react";

const COLLAPSED_GROUPS_KEY = "minerva.navCollapsed";

function readCollapsed(): readonly string[] {
  try {
    const parsed: unknown = JSON.parse(window.localStorage.getItem(COLLAPSED_GROUPS_KEY) ?? "[]");
    return Array.isArray(parsed) ? parsed.filter((id): id is string => typeof id === "string") : [];
  } catch {
    return [];
  }
}

/** Which nav groups the viewer collapsed; a per-viewer convenience, so storage failures are ignored. */
export function useCollapsedGroups() {
  const [collapsed, setCollapsed] = useState<readonly string[]>(readCollapsed);

  const update = useCallback((change: (current: readonly string[]) => readonly string[]) => {
    setCollapsed((current) => {
      const next = change(current);
      if (next === current) return current;
      try {
        window.localStorage.setItem(COLLAPSED_GROUPS_KEY, JSON.stringify(next));
      } catch {
        // Not remembering is harmless.
      }
      return next;
    });
  }, []);

  const toggle = useCallback(
    (groupId: string) =>
      update((current) => (current.includes(groupId) ? current.filter((id) => id !== groupId) : [...current, groupId])),
    [update],
  );

  /** Opens the given groups; a no-op for those that are already open. */
  const expand = useCallback(
    (groupIds: readonly string[]) =>
      update((current) =>
        groupIds.some((id) => current.includes(id)) ? current.filter((id) => !groupIds.includes(id)) : current,
      ),
    [update],
  );

  return { collapsed, toggle, expand };
}
