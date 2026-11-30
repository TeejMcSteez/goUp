import { useState, useCallback } from "react";

const STORAGE_PREFIX = "goUp_state:";

/**
 * useState backed by localStorage so the value survives view changes and
 * reloads. `allowed` guards against stale/tampered stored values: anything
 * not in the list falls back to `defaultValue`.
 */
export default function usePersistentState<T extends string | number | boolean>(
  key: string,
  defaultValue: T,
  allowed: readonly T[],
): [T, (next: T) => void] {
  const storageKey = `${STORAGE_PREFIX}${key}`;

  const [value, setValue] = useState<T>(() => {
    try {
      const stored = localStorage.getItem(storageKey);
      if (stored === null) return defaultValue;
      const parsed = JSON.parse(stored) as unknown;
      return allowed.includes(parsed as T) ? (parsed as T) : defaultValue;
    } catch {
      return defaultValue;
    }
  });

  const set = useCallback(
    (next: T) => {
      setValue(next);
      try {
        localStorage.setItem(storageKey, JSON.stringify(next));
      } catch {
        // Storage full or unavailable (e.g. private mode); keep in-memory value.
      }
    },
    [storageKey],
  );

  return [value, set];
}
