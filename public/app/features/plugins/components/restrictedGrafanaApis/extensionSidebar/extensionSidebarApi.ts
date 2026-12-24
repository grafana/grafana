import { type ExtensionSidebarAPI } from '@grafana/data';
import { ASSISTANT_APP_ID } from 'app/core/appPluginIds';
import {
  canFloatExtensionSidebar,
  canPlaceExtensionSidebar,
  type ExtensionSidebarPlacement,
  type FloatingExtensionSidebarHeightOptions,
  getExtensionSidebarPlacement,
  getRequestedExtensionSidebarDockSide,
  setExtensionSidebarPlacement,
  setFloatingExtensionSidebarHeightOptions,
  subscribeToExtensionSidebarPopOut,
  subscribeToExtensionSidebarPresentation,
  subscribeToFloatingExtensionSidebarCollapse,
  trackExtensionSidebarPopOut,
} from 'app/core/components/AppChrome/ExtensionSidebar/extensionSidebarLayout';

const PLACEMENTS: readonly ExtensionSidebarPlacement[] = ['left', 'right', 'bottom', 'floating'];

function isPlacement(value: unknown): value is ExtensionSidebarPlacement {
  return PLACEMENTS.some((placement) => placement === value);
}

function isPositiveNumber(value: unknown): value is number {
  return typeof value === 'number' && Number.isFinite(value) && value > 0;
}

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === 'object' && value !== null;
}

/**
 * The floating height in what a plugin passed to `setSizing`, which untyped code calls too: without a usable `min`
 * core shows no height handles, and a `collapsed` that is not below `min` is left out.
 */
function toFloatingHeightOptions(sizing: unknown): FloatingExtensionSidebarHeightOptions | null {
  const height = isRecord(sizing) && isRecord(sizing.floating) ? sizing.floating.height : undefined;
  if (!isRecord(height) || !isPositiveNumber(height.min)) {
    return null;
  }
  const minHeight = Math.round(height.min);
  const collapsedHeight = isPositiveNumber(height.collapsed) ? Math.round(height.collapsed) : 0;
  return collapsedHeight > 0 && collapsedHeight < minHeight ? { minHeight, collapsedHeight } : { minHeight };
}

/**
 * The `extensionSidebar` handle for one plugin. What it lays out or moves is that plugin's own sidebar: one that
 * cannot float or pick a side has none to move.
 */
export function createExtensionSidebarApi(pluginId: string): ExtensionSidebarAPI {
  const getPlacement = (): ExtensionSidebarPlacement => getExtensionSidebarPlacement(pluginId);
  const setPlacement = (placement: ExtensionSidebarPlacement): void => {
    // Plugins call this from untyped code too; anything else is not a placement.
    if (isPlacement(placement) && canPlaceExtensionSidebar()) {
      setExtensionSidebarPlacement(placement, 'plugin', pluginId);
    }
  };

  return {
    canFloat: () => canFloatExtensionSidebar(),
    setPresentation: (presentation) => {
      // Plugins call this from untyped code too; anything else is not a layout. Docking keeps the side last docked on.
      if (presentation === 'docked' || presentation === 'floating') {
        setExtensionSidebarPlacement(
          presentation === 'floating' ? 'floating' : getRequestedExtensionSidebarDockSide(pluginId),
          'plugin',
          pluginId
        );
      }
    },
    subscribeToCollapse: (listener) => {
      if (typeof listener !== 'function') {
        return () => {};
      }
      return subscribeToFloatingExtensionSidebarCollapse(listener);
    },
    canDragToFloat: () => canFloatExtensionSidebar(),
    // Not behind the floating flag: Composer floats the sidebar without it.
    setSizing: (sizing) => {
      setFloatingExtensionSidebarHeightOptions(toFloatingHeightOptions(sizing));
    },
    // Absent while placements are off, so an extension keeps the controls it shows on a core without them. Read when
    // the extension reads them, after the flags load.
    get subscribeToPopOut() {
      return canPlaceExtensionSidebar() ? subscribeToPopOut : undefined;
    },
    get trackPopOut() {
      return canPlaceExtensionSidebar() ? trackPopOut : undefined;
    },
    get getPlacement() {
      return canPlaceExtensionSidebar() ? getPlacement : undefined;
    },
    get setPlacement() {
      return canPlaceExtensionSidebar() ? setPlacement : undefined;
    },
    get subscribeToPlacement() {
      return canPlaceExtensionSidebar() ? subscribeToPlacement : undefined;
    },
  };
}

const apis = new Map<string, ExtensionSidebarAPI>();

/** The handle `pluginId` gets: the same one on every call, and a different one from another plugin's. */
export function getExtensionSidebarApi(pluginId: string): ExtensionSidebarAPI {
  let api = apis.get(pluginId);
  if (!api) {
    api = createExtensionSidebarApi(pluginId);
    apis.set(pluginId, api);
  }
  return api;
}

/** The Assistant's handle. */
export const extensionSidebarApi = getExtensionSidebarApi(ASSISTANT_APP_ID);

function subscribeToPopOut(listener: () => void): () => void {
  if (typeof listener !== 'function') {
    return () => {};
  }
  return subscribeToExtensionSidebarPopOut(listener);
}

function trackPopOut(popIn: () => void): () => void {
  if (typeof popIn !== 'function') {
    return () => {};
  }
  return trackExtensionSidebarPopOut(popIn);
}

function subscribeToPlacement(listener: () => void): () => void {
  if (typeof listener !== 'function') {
    return () => {};
  }
  return subscribeToExtensionSidebarPresentation(listener);
}
