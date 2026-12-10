import { type ExtensionSidebarAPI } from '@grafana/data';
import {
  canChooseExtensionSidebarDockSide,
  canPlaceExtensionSidebar,
  canPluginFloatExtensionSidebar,
  type ExtensionSidebarPlacement,
  type FloatingExtensionSidebarHeightOptions,
  getExtensionSidebarPlacement,
  getRequestedExtensionSidebarDockSide,
  isFloatingExtensionSidebarPlugin,
  isDefaultExtensionSidebarPlugin,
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
 * The `extensionSidebar` restricted API for `pluginId`: each call moves that plugin's own sidebar, so two plugins
 * open at once never move each other. The id is the one Grafana loads the plugin for. Floating, collapsing and
 * popping out are for a plugin that draws its own floating surface; any other moves between the edges only.
 */
export function createExtensionSidebarApi(pluginId: string): ExtensionSidebarAPI {
  const floats = isFloatingExtensionSidebarPlugin(pluginId);
  // With placements off only the Assistant floats, as before.
  const canFloat = () => canPluginFloatExtensionSidebar(pluginId);

  const getPlacement = (): ExtensionSidebarPlacement => getExtensionSidebarPlacement(pluginId);
  const setPlacement = (placement: ExtensionSidebarPlacement): void => {
    // Plugins call this from untyped code too; anything else is not a placement. A plugin that cannot choose its side
    // docks on the right, so a side it asks for is not stored, or core would later read it as where it is.
    if (
      isPlacement(placement) &&
      canPlaceExtensionSidebar() &&
      (placement === 'floating' || canChooseExtensionSidebarDockSide(pluginId))
    ) {
      setExtensionSidebarPlacement(placement, 'plugin', pluginId);
    }
  };
  const subscribeToPlacement = (listener: () => void): (() => void) => {
    if (typeof listener !== 'function') {
      return () => {};
    }
    return subscribeToExtensionSidebarPresentation(listener);
  };

  return {
    canFloat,
    setPresentation: (presentation) => {
      // Plugins call this from untyped code too; anything else is not a layout. Docking keeps the side last docked on.
      if (presentation === 'docked' || (presentation === 'floating' && canFloat())) {
        setExtensionSidebarPlacement(
          presentation === 'floating' ? 'floating' : getRequestedExtensionSidebarDockSide(pluginId),
          'plugin',
          pluginId
        );
      }
    },
    subscribeToCollapse: (listener) => {
      if (typeof listener !== 'function' || !floats) {
        return () => {};
      }
      return subscribeToFloatingExtensionSidebarCollapse(listener, pluginId);
    },
    canDragToFloat: canFloat,
    // Not behind the floating flag: Composer floats the sidebar without it. Each plugin declares its own heights.
    setSizing: (sizing) => {
      setFloatingExtensionSidebarHeightOptions(toFloatingHeightOptions(sizing), pluginId);
    },
    // Absent while placements are off, so an extension keeps the controls it shows on a core without them. Read when
    // the extension reads them, after the flags load. Core's pop-out controls are the Chat button's, so the Assistant's.
    get subscribeToPopOut() {
      return isDefaultExtensionSidebarPlugin(pluginId) && canPlaceExtensionSidebar() ? subscribeToPopOut : undefined;
    },
    get trackPopOut() {
      return isDefaultExtensionSidebarPlugin(pluginId) && canPlaceExtensionSidebar() ? trackPopOut : undefined;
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
