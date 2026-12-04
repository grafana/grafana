import { type ComponentType } from 'react';

import { withErrorBoundary } from '@grafana/ui';

import { logError } from '../Analytics';

interface ExtensionSlotOptions {
  /** Called when an error is displayed, so the title is translated lazily rather than at registration time. */
  getTitle: () => string;
}

/**
 * Creates a slot for a component registered from outside of this repo (e.g. enterprise).
 * The registered component is wrapped in an error boundary once, at registration time, so the component
 * type stays stable across renders and the registered component is not remounted.
 */
export function createExtensionSlot<P extends {}>({ getTitle }: ExtensionSlotOptions) {
  let Registered: ComponentType<P> | null = null;

  const Slot: ComponentType<P> = (props) => (Registered ? <Registered {...props} /> : null);

  function register(component: ComponentType<P> | null) {
    Registered = component
      ? withErrorBoundary(component, {
          get title() {
            return getTitle();
          },
          style: 'alertbox',
          errorLogger: logError,
        })
      : null;
  }

  return { Slot, register };
}
