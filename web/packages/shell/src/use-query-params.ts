import { useCallback, useMemo } from "react";
import { useSearchParams } from "react-router-dom";

const FACET_PREFIX = "f.";

/**
 * Select-filter values kept in the URL as `f.<id>=<value>`, so a filtered list
 * can be shared. Only the given ids are read; empty values drop the param.
 */
export function useFacetParams(ids: readonly string[]) {
  const [params, setParams] = useSearchParams();
  const key = ids.join("\u0000");
  const values = useMemo(() => {
    const out: Record<string, string> = {};
    for (const id of key ? key.split("\u0000") : []) {
      const v = params.get(FACET_PREFIX + id);
      if (v) out[id] = v;
    }
    return out;
  }, [params, key]);
  const setValues = useCallback(
    (next: Record<string, string>) => {
      setParams(
        (current) => {
          const updated = new URLSearchParams(current);
          for (const id of key ? key.split("\u0000") : []) {
            if (next[id]) updated.set(FACET_PREFIX + id, next[id]);
            else updated.delete(FACET_PREFIX + id);
          }
          return updated;
        },
        { replace: true },
      );
    },
    [key, setParams],
  );
  return [values, setValues] as const;
}
