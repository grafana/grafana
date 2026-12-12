import { ASSISTANT_PLUGIN_ID } from '@grafana/assistant';
import { store } from '@grafana/data';
import { canHaveMultipleExtensionSidebars } from 'app/core/components/AppChrome/ExtensionSidebar/extensionSidebarLayout';
import {
  getComponentMetaFromComponentId,
  getStoredOpenExtensionSidebarComponentIds,
} from 'app/core/components/AppChrome/ExtensionSidebar/extensionSidebarUtils';

// Active conversation id stored by the assistant app.
const ACTIVE_ASSISTANT_CHAT_ID_KEY = 'grafana-assistant-active-chat-id';

/**
 * Whether the assistant chat is open in the extension sidebar, beside any other plugin open there.
 *
 * Hook-free on purpose, so imperative code can use it: it reads the same localStorage keys
 * `useExtensionSidebarContext()` mirrors its state to. While only one sidebar may be open it ignores the open list, as
 * the provider does: an earlier page with the flags on may have left one that nothing has cleared yet.
 */
function isAssistantVisible(): boolean {
  return getStoredOpenExtensionSidebarComponentIds(canHaveMultipleExtensionSidebars()).some(
    (componentId) => getComponentMetaFromComponentId(componentId)?.pluginId === ASSISTANT_PLUGIN_ID
  );
}

/**
 * The chat to append to when opening the assistant, or `undefined` to start a fresh one.
 *
 * Targeting the active chat is what makes an entry point land as a follow-up while the assistant
 * is on screen; without it the assistant app starts a new conversation over the one the user is
 * reading. When it isn't on screen, a new chat is what we want.
 */
export function getAssistantChatIdToContinue(): string | undefined {
  if (!isAssistantVisible()) {
    return undefined;
  }

  return store.get(ACTIVE_ASSISTANT_CHAT_ID_KEY) ?? undefined;
}
