import { type ComponentType } from 'react';

import { ErrorBoundaryAlert } from '@grafana/ui';

import { logError } from '../Analytics';

interface ExtensionSlotOptions<P> {
  /** Called when an error is displayed, so the title is translated lazily rather than at registration time. */
  getTitle: () => string;
}

/**
 * Creates a slot for a component registered from outside of this repo (e.g. enterprise).
 * The registered component is rendered inside an error boundary that lives in the slot, so the component
 * type stays stable across renders and the registered component is not remounted.
 * The boundary has no reset dependencies: a crashed slot keeps its fallback until it unmounts.
 */
export function createExtensionSlot<P extends {}>({ getTitle }: ExtensionSlotOptions<P>) {
  let Registered: ComponentType<P> | null = null;

  const Slot: ComponentType<P> = (props) =>
    Registered ? (
      <ErrorBoundaryAlert title={getTitle()} style="alertbox" errorLogger={logError}>
        <Registered {...props} />
      </ErrorBoundaryAlert>
    ) : null;

  function register(component: ComponentType<P> | null) {
    Registered = component;
  }

  return { Slot, register };
}
