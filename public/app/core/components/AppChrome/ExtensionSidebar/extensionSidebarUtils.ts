// Deliberately free of React and of ExtensionSidebarProvider: non-component modules need the
// sidebar's persisted state, and importing the provider to get it drags the whole React module
// into their graph.

import { store } from '@grafana/data';

/** The most recently opened sidebar component, kept for code that reads one; see the open list below. */
export const EXTENSION_SIDEBAR_DOCKED_LOCAL_STORAGE_KEY = 'grafana.navigation.extensionSidebarDocked';
/** Every open sidebar component, oldest first, as a JSON array of component ids. */
export const EXTENSION_SIDEBAR_OPEN_LOCAL_STORAGE_KEY = 'grafana.navigation.extensionSidebarOpen';

/**
 * The sidebar components open when the page last saved them, oldest first: the open list, or the single docked
 * component a page from before the list saved. While only one sidebar may be open (`multiple` false) the open list is
 * not read: it is not saved either, and the older key alone says what is open, as it always did.
 */
export function getStoredOpenExtensionSidebarComponentIds(multiple = true): string[] {
  try {
    const stored: unknown = multiple ? store.getObject(EXTENSION_SIDEBAR_OPEN_LOCAL_STORAGE_KEY) : undefined;
    if (Array.isArray(stored)) {
      return stored.filter(
        (id): id is string => typeof id === 'string' && getComponentMetaFromComponentId(id) !== undefined
      );
    }
    const docked = store.get(EXTENSION_SIDEBAR_DOCKED_LOCAL_STORAGE_KEY);
    return docked && getComponentMetaFromComponentId(docked) ? [docked] : [];
  } catch {
    return [];
  }
}

export function getComponentIdFromComponentMeta(pluginId: string, componentTitle: string) {
  return JSON.stringify({ pluginId, componentTitle });
}

export function getComponentMetaFromComponentId(
  componentId: string
): { pluginId: string; componentTitle: string } | undefined {
  try {
    const parsed = JSON.parse(componentId);
    if (
      typeof parsed === 'object' &&
      parsed !== null &&
      'pluginId' in parsed &&
      'componentTitle' in parsed &&
      typeof parsed.pluginId === 'string' &&
      typeof parsed.componentTitle === 'string'
    ) {
      return parsed;
    }
    return undefined;
  } catch (error) {
    return undefined;
  }
}
