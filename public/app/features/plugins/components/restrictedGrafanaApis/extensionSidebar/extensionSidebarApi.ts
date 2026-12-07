import { type ExtensionSidebarAPI } from '@grafana/data';
import {
  canPlaceExtensionSidebar,
  canPluginFloatExtensionSidebar,
  type ExtensionSidebarPlacement,
  getExtensionSidebarPlacement,
  getRequestedExtensionSidebarDockSide,
  isFloatingExtensionSidebarPlugin,
  isDefaultExtensionSidebarPlugin,
  setExtensionSidebarPlacement,
  subscribeToExtensionSidebarPopOut,
  subscribeToExtensionSidebarPresentation,
  subscribeToFloatingExtensionSidebarCollapse,
  trackExtensionSidebarPopOut,
} from 'app/core/components/AppChrome/ExtensionSidebar/extensionSidebarLayout';

const PLACEMENTS: readonly ExtensionSidebarPlacement[] = ['left', 'right', 'bottom', 'floating'];

function isPlacement(value: unknown): value is ExtensionSidebarPlacement {
  return PLACEMENTS.some((placement) => placement === value);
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
    // Plugins call this from untyped code too; anything else is not a placement.
    if (isPlacement(placement) && canPlaceExtensionSidebar()) {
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
