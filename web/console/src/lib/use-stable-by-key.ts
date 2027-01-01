import { useRef } from "react";

/**
 * `value`, but with a reference that only changes when `key` does.
 *
 * For values that are rebuilt every render (such as the array `useQueries` returns) yet only carry new
 * information when a cheap primitive key changes. It lets an effect depend on the value itself instead of
 * a hand-picked fingerprint, without re-running on every render.
 */
export function useStableByKey<T>(value: T, key: string): T {
  const held = useRef({ key, value });
  if (held.current.key !== key) {
    held.current = { key, value };
  }
  return held.current.value;
}
