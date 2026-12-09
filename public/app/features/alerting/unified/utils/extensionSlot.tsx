import { type ComponentType } from 'react';

import { ErrorBoundaryAlert } from '@grafana/ui';

import { logError } from '../Analytics';

interface ExtensionSlotOptions<P> {
  /** Called when an error is displayed, so the title is translated lazily rather than at registration time. */
  getTitle: () => string;
  /**
   * Returns primitive values that identify the meaningful input of the slot. When any of them changes
   * while the error boundary shows its fallback, the registered component is rendered again.
   * Do not return callbacks or other values with unstable identity.
   */
  getResetDeps?: (props: P) => unknown[];
}

/**
 * Creates a slot for a component registered from outside of this repo (e.g. enterprise).
 * The registered component is rendered inside an error boundary that lives in the slot, so the component
 * type stays stable across renders and the registered component is not remounted.
 */
export function createExtensionSlot<P extends {}>({ getTitle, getResetDeps }: ExtensionSlotOptions<P>) {
  let Registered: ComponentType<P> | null = null;

  const Slot: ComponentType<P> = (props) =>
    Registered ? (
      <ErrorBoundaryAlert
        title={getTitle()}
        style="alertbox"
        errorLogger={logError}
        dependencies={getResetDeps?.(props)}
      >
        <Registered {...props} />
      </ErrorBoundaryAlert>
    ) : null;

  function register(component: ComponentType<P> | null) {
    Registered = component;
  }

  return { Slot, register };
}
