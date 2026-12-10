import { useCallback, useEffect, useSyncExternalStore } from 'react';

import { type VizPanel } from '@grafana/scenes';

/**
 * How long a panel keeps showing its quick edits after its popover closes. A stray hover over something else and
 * back keeps them; going off to edit something else for longer brings back the panel's actions.
 */
export const QUICK_EDITS_RESET_DELAY_MS = 5000;

/** How long a request from the quick edits shortcut waits for the panel's popover to open and take it. */
export const QUICK_EDITS_REQUEST_TIMEOUT_MS = 1000;

// Keyed by the panel itself rather than its key, as keys like `panel-1` repeat on every dashboard.
const shown = new WeakSet<VizPanel>();
const resets = new WeakMap<VizPanel, ReturnType<typeof setTimeout>>();
const requested = new WeakSet<VizPanel>();
const requestTimeouts = new WeakMap<VizPanel, ReturnType<typeof setTimeout>>();
const listeners = new Set<() => void>();

function notify() {
  listeners.forEach((listener) => listener());
}

function subscribe(listener: () => void) {
  listeners.add(listener);
  return () => {
    listeners.delete(listener);
  };
}

function setShown(key: VizPanel, show: boolean) {
  if (show === shown.has(key)) {
    return;
  }
  if (show) {
    shown.add(key);
  } else {
    shown.delete(key);
  }
  notify();
}

function clearRequest(key: VizPanel) {
  clearTimeout(requestTimeouts.get(key));
  requestTimeouts.delete(key);
  if (requested.delete(key)) {
    notify();
  }
}

/**
 * Asks the panel's edit popover to open on its quick edits, as the quick edits shortcut does. The popover's content
 * answers it, as only it knows whether the panel offers quick edits there. A request no popover takes, e.g. because it
 * can't open, lapses, so it doesn't show the quick edits the next time the popover opens.
 */
export function requestPanelQuickEdits(key: VizPanel) {
  clearRequest(key);
  requested.add(key);
  requestTimeouts.set(
    key,
    setTimeout(() => clearRequest(key), QUICK_EDITS_REQUEST_TIMEOUT_MS)
  );
  notify();
}

/** Whether a request for the panel's quick edits waits for its popover. */
export function usePanelQuickEditsRequested(key: VizPanel): boolean {
  return useSyncExternalStore(subscribe, () => requested.has(key));
}

/** Takes the waiting request for the panel's quick edits, so it is answered once. Whether there was one. */
export function takePanelQuickEditsRequest(key: VizPanel): boolean {
  if (!requested.has(key)) {
    return false;
  }
  clearRequest(key);
  return true;
}

/** Shows the panel's quick edits in its popover. Whether they were showing already. */
export function showPanelQuickEdits(key: VizPanel): boolean {
  const wasShown = shown.has(key);
  setShown(key, true);
  return wasShown;
}

function cancelReset(key: VizPanel) {
  clearTimeout(resets.get(key));
  resets.delete(key);
}

/**
 * Whether the panel's edit popover shows its quick edits instead of its actions. Lives outside the popover, as its
 * content unmounts each time it closes. Call it from content that is mounted only while the popover is open.
 */
export function usePanelQuickEditsView(key: VizPanel): [boolean, (show: boolean) => void] {
  const isShown = useSyncExternalStore(subscribe, () => shown.has(key));

  useEffect(() => {
    cancelReset(key);
    return () => {
      if (!shown.has(key)) {
        return;
      }
      resets.set(
        key,
        setTimeout(() => {
          resets.delete(key);
          setShown(key, false);
        }, QUICK_EDITS_RESET_DELAY_MS)
      );
    };
  }, [key]);

  const setView = useCallback((show: boolean) => setShown(key, show), [key]);
  return [isShown, setView];
}
