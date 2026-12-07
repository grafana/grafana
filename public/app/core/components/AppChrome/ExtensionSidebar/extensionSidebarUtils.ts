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
 * component a page from before the list saved.
 */
export function getStoredOpenExtensionSidebarComponentIds(): string[] {
  try {
    const stored: unknown = store.getObject(EXTENSION_SIDEBAR_OPEN_LOCAL_STORAGE_KEY);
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

/** Saves the open sidebar components, oldest first, and the most recent one under the older key. */
export function storeOpenExtensionSidebarComponentIds(componentIds: string[]): void {
  try {
    const mostRecent = componentIds[componentIds.length - 1];
    if (mostRecent === undefined) {
      store.delete(EXTENSION_SIDEBAR_OPEN_LOCAL_STORAGE_KEY);
      store.delete(EXTENSION_SIDEBAR_DOCKED_LOCAL_STORAGE_KEY);
      return;
    }
    store.setObject(EXTENSION_SIDEBAR_OPEN_LOCAL_STORAGE_KEY, componentIds);
    store.set(EXTENSION_SIDEBAR_DOCKED_LOCAL_STORAGE_KEY, mostRecent);
  } catch {
    // Kept for this page load only.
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
