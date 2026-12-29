import { useCallback, useRef, useState } from 'react';

/** Clears the previous failure and resolves to whether the action succeeded. Never rejects. */
export type RunAction = (action: Promise<unknown>) => Promise<boolean>;

/** Keeps the failure of the latest user action for display. */
export function useAction(): { run: RunAction; error: unknown } {
  const [error, setError] = useState<unknown>();
  const latestAction = useRef(0);
  const run = useCallback<RunAction>((action) => {
    const actionId = ++latestAction.current;
    setError(undefined);
    return action.then(
      () => true,
      (failure: unknown) => {
        if (actionId === latestAction.current) {
          setError(failure);
        }
        return false;
      }
    );
  }, []);

  return { run, error };
}
