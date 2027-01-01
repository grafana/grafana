import { useCallback, useSyncExternalStore } from 'react';

import type { DashboardScene } from '../scene/DashboardScene';

const noop = () => {};

/**
 * Whether Composer's overlay holds presses on the dashboard body: while a pick is pending (any tool but the plugin's
 * Pointer tool, which is Select turned off), while the session is paused for a turn, and while a capture renders.
 * Otherwise the body works as it does outside Composer.
 */
export function useComposerHoldsBody(dashboard: DashboardScene): boolean {
  // Not subscribed to the scene: callers already re-render on mode changes, and a session that ends notifies its
  // listeners with its overlay state reset.
  const session = dashboard.getComposerSession();
  const subscribe = useCallback((listener: () => void) => session?.subscribe(listener) ?? noop, [session]);
  return useSyncExternalStore(subscribe, () => {
    const state = session?.getOverlayState();
    return Boolean(state && (state.picking || state.paused || state.capturing));
  });
}
