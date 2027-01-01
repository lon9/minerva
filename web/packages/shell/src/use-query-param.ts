import { useCallback } from "react";
import { useSearchParams } from "react-router-dom";

/**
 * A string state kept in the URL query (filters, search terms), so a copied
 * link reproduces the view. Empty values drop the param, and `replace` keeps
 * typing from filling the history.
 */
export function useQueryParam(name: string): readonly [string, (value: string) => void] {
  const [params, setParams] = useSearchParams();
  const value = params.get(name) ?? "";
  const setValue = useCallback(
    (next: string) => {
      setParams(
        (current) => {
          const updated = new URLSearchParams(current);
          if (next) updated.set(name, next);
          else updated.delete(name);
          return updated;
        },
        { replace: true },
      );
    },
    [name, setParams],
  );
  return [value, setValue] as const;
}
