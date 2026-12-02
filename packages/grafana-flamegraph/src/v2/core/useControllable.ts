import { useCallback, useState } from 'react';

/**
 * Controlled/uncontrolled state helper. When `controlled` is undefined the value is owned internally and starts at
 * `defaultValue`; `onChange` still fires on every set. When `controlled` is defined the host owns the value.
 */
export function useControllable<T>(
  controlled: T | undefined,
  onChange: ((value: T) => void) | undefined,
  defaultValue: T
): [T, (value: T) => void] {
  const [internal, setInternal] = useState<T>(defaultValue);
  const isControlled = controlled !== undefined;
  const value = controlled !== undefined ? controlled : internal;

  const set = useCallback(
    (next: T) => {
      onChange?.(next);
      if (!isControlled) {
        setInternal(next);
      }
    },
    [isControlled, onChange]
  );

  return [value, set];
}
