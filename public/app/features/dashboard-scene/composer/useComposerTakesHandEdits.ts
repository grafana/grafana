import { useCallback, useSyncExternalStore } from 'react';

import type { DashboardScene } from '../scene/DashboardScene';

const noop = () => {};

/**
 * Whether a Composer session on `dashboard` takes a person's edits: neither a paused turn nor a capture holds the
 * overlay. A pending pick does not count, as the overlay leaves presses on the hover actions to them. False without a
 * session.
 */
export function useComposerTakesHandEdits(dashboard: DashboardScene): boolean {
  // Not subscribed to the scene: callers already re-render on mode changes, which is when a session starts or ends.
  const session = dashboard.getComposerSession();
  const subscribe = useCallback((listener: () => void) => session?.subscribe(listener) ?? noop, [session]);
  return useSyncExternalStore(subscribe, () => {
    if (!session) {
      return false;
    }
    const { paused, capturing } = session.getOverlayState();
    return !paused && !capturing;
  });
}
