import { useSyncExternalStore } from 'react';

import { ASSISTANT_APP_ID } from 'app/core/appPluginIds';
import { appEvents } from 'app/core/app_events';
import { useExtensionSidebarContext } from 'app/core/components/AppChrome/ExtensionSidebar/ExtensionSidebarProvider';
import { getComponentIdFromComponentMeta } from 'app/core/components/AppChrome/ExtensionSidebar/extensionSidebarUtils';
import { OpenExtensionSidebarEvent } from 'app/types/events';

import {
  getSupportedComposerResources,
  requestComposerEnter,
  subscribeToComposerEnterRequests,
} from './composerEntryRequests';
import { type ComposerResource, type ComposerTarget } from './types';

/**
 * How Grafana asks Assistant to enter Composer on a `resource`.
 * Used for Assistant's own edit, and for the notebook mode switch.
 * Undefined until Assistant has a sidebar to show and a listener for that document. Updates when that changes.
 * The request opens the sidebar if needed and passes the target. Grafana does not enter Composer itself.
 * With `assistantEdit`, the request is for the edit Grafana just opened in Editing.
 */
export function useAssistantComposerEntry(
  resource: ComposerResource
): { request: (target: ComposerTarget, options?: { assistantEdit?: boolean }) => void } | undefined {
  const { availableComponents, dockedComponentId } = useExtensionSidebarContext();
  const supported = useSyncExternalStore(subscribeToComposerEnterRequests, getSupportedComposerResources);
  const componentTitle = availableComponents.get(ASSISTANT_APP_ID)?.addedComponents[0]?.title;
  if (!componentTitle || !supported.includes(resource)) {
    return undefined;
  }
  return {
    request: (target, { assistantEdit = false } = {}) => {
      if (dockedComponentId === getComponentIdFromComponentMeta(ASSISTANT_APP_ID, componentTitle)) {
        requestComposerEnter(target, { assistantEdit });
        return;
      }
      // The request floats the closed sidebar before it opens, so its first paint is never the docked column.
      if (requestComposerEnter(target, { float: true, assistantEdit })) {
        appEvents.publish(new OpenExtensionSidebarEvent({ pluginId: ASSISTANT_APP_ID, componentTitle }));
      }
    },
  };
}
