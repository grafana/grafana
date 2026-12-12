import {
  createContext,
  type ReactNode,
  useCallback,
  useContext,
  useEffect,
  useLayoutEffect,
  useState,
  useMemo,
  useRef,
  useSyncExternalStore,
} from 'react';
import { useAsync, useLocalStorage, useWindowSize } from 'react-use';

import { PluginExtensionPoints, store } from '@grafana/data';
import { getAppEvents, reportInteraction, usePluginLinks, locationService } from '@grafana/runtime';
import {
  useFlagGrafanaExtensionSidebarFloating,
  useFlagGrafanaExtensionSidebarMultiple,
  useFlagGrafanaExtensionSidebarPlacements,
} from '@grafana/runtime/internal';
import { ASSISTANT_APP_ID } from 'app/core/appPluginIds';
import { useMediaQueryMinWidth } from 'app/core/hooks/useMediaQueryMinWidth';
import { type ExtensionPointPluginMeta } from 'app/features/plugins/extensions/appUtils';
import { getExtensionPointPluginMeta } from 'app/features/plugins/extensions/utils';
import { CloseExtensionSidebarEvent, OpenExtensionSidebarEvent, ToggleExtensionSidebarEvent } from 'app/types/events';

import {
  DEFAULT_EXTENSION_SIDEBAR_HEIGHT,
  DEFAULT_EXTENSION_SIDEBAR_WIDTH,
  DEFAULT_FLOATING_EXTENSION_SIDEBAR_WIDTH,
  getMaxExtensionSidebarHeight,
  getMaxFloatingExtensionSidebarHeight,
  MAX_EXTENSION_SIDEBAR_WIDTH,
  MIN_EXTENSION_SIDEBAR_HEIGHT,
  MIN_EXTENSION_SIDEBAR_WIDTH,
  MAX_FLOATING_EXTENSION_SIDEBAR_WIDTH,
  MIN_FLOATING_EXTENSION_SIDEBAR_WIDTH,
} from './constants';
import {
  canChooseExtensionSidebarDockSide,
  type ExtensionSidebarDockSide,
  type ExtensionSidebarPlacement,
  type ExtensionSidebarPresentation,
  type FloatingExtensionSidebarHeightOptions,
  getEffectiveExtensionSidebarPresentation,
  getExtensionSidebarLayoutVersion,
  getExtensionSidebarPlacement,
  getFloatingExtensionSidebarHeightOptions,
  getLastMovedExtensionSidebarPlugin,
  getRequestedExtensionSidebarDockSide,
  getFloatingStorageKey,
  getRequestedExtensionSidebarPresentation,
  getPreferredExtensionSidebarDockSide,
  isHeldByFloatingHolds,
  setAutomaticExtensionSidebarDockSide,
  holdFloatingExtensionSidebar,
  isExtensionSidebarFloatingOverridden,
  isFloatingExtensionSidebarHeld,
  notifyExtensionSidebarClosed,
  releaseFloatingExtensionSidebarHolds,
  resolveExtensionSidebarDockSide,
  resolveExtensionSidebarPresentation,
  setFloatingExtensionSidebarHeightOptions,
  subscribeToExtensionSidebarPresentation,
} from './extensionSidebarLayout';
import {
  getComponentMetaFromComponentId,
  getStoredOpenExtensionSidebarComponentIds,
  storeOpenExtensionSidebarComponentIds,
} from './extensionSidebarUtils';

const EXTENSION_SIDEBAR_WIDTH_LOCAL_STORAGE_KEY = 'grafana.navigation.extensionSidebarWidth';
const EXTENSION_SIDEBAR_LEFT_WIDTH_LOCAL_STORAGE_KEY = 'grafana.navigation.extensionSidebarLeftWidth';
const EXTENSION_SIDEBAR_HEIGHT_LOCAL_STORAGE_KEY = 'grafana.navigation.extensionSidebarHeight';
const FLOATING_EXTENSION_SIDEBAR_WIDTH_LOCAL_STORAGE_KEY = 'grafana.navigation.extensionSidebarFloatingWidth';
const FLOATING_EXTENSION_SIDEBAR_HEIGHT_LOCAL_STORAGE_KEY = 'grafana.navigation.extensionSidebarFloatingHeight';
const PERMITTED_EXTENSION_SIDEBAR_PLUGINS = [
  'grafana-assistant-app',
  'grafana-assistantonboarding-app',
  'grafana-dash-app',
  // The docs plugin ID is transitioning from grafana-grafanadocsplugin-app to grafana-pathfinder-app.
  // Support both until that migration is complete.
  'grafana-grafanadocsplugin-app',
  'grafana-pathfinder-app',
  'grafana-grotfood-app',
];

/**
 * One open sidebar: a plugin's component, docked on an edge of the page or floating over it. While more than one can
 * be open (`grafana.extensionSidebarMultiple`), each edge holds at most one, floating takes no edge, and at most
 * two are open.
 */
export type ExtensionSidebarSlot = {
  componentId: string;
  pluginId: string;
  /** How this sidebar is laid out; floating only for a plugin that supports it. */
  presentation: ExtensionSidebarPresentation;
  /** The edge it docks on. Only applies while `presentation` is `docked`. */
  dockSide: ExtensionSidebarDockSide;
  /** It floats but a page holds it hidden; see `ExtensionSidebarContextType.floatingHidden`. */
  floatingHidden: boolean;
  props?: Record<string, unknown>;
};

export type ExtensionSidebarContextType = {
  /**
   * Whether any extension sidebar is open.
   */
  isOpen: boolean;
  /**
   * Every open sidebar, oldest first. The fields below without a component of their own describe the last one.
   */
  slots: ExtensionSidebarSlot[];
  /**
   * Sidebars still open that a narrow window hides: kept mounted, not shown, so they come back as they were.
   */
  hiddenSlots: ExtensionSidebarSlot[];
  /**
   * The id of the most recently opened component. If the id is undefined, nothing is open.
   */
  dockedComponentId: string | undefined;
  /**
   * Opens `componentId`, closing whatever held its edge; `undefined` closes every open sidebar.
   */
  setDockedComponentId: (componentId: string | undefined) => void;
  /**
   * Whether `componentId` is open.
   */
  isComponentOpen: (componentId: string) => boolean;
  /**
   * Opens `componentId` with `props`, closing whatever held its edge.
   */
  openComponent: (componentId: string, props?: Record<string, unknown>) => void;
  /**
   * Closes `componentId`, leaving any other open sidebar as it is.
   */
  closeComponent: (componentId: string) => void;
  /**
   * A map of all components that are available for the extension point.
   */
  availableComponents: ExtensionPointPluginMeta;
  /**
   * The width of the extension sidebar.
   */
  extensionSidebarWidth: number;
  /**
   * Set the width of the extension sidebar.
   */
  setExtensionSidebarWidth: (width: number) => void;
  /**
   * The width of the extension sidebar docked on the left, kept apart from the right dock's.
   */
  extensionSidebarLeftWidth: number;
  /**
   * Set the width of the extension sidebar docked on the left.
   */
  setExtensionSidebarLeftWidth: (width: number) => void;
  /**
   * The height of the extension sidebar docked at the bottom, kept apart from the width it docks on a side with.
   */
  extensionSidebarHeight: number;
  /**
   * Set the height of the extension sidebar docked at the bottom.
   */
  setExtensionSidebarHeight: (height: number) => void;
  /**
   * The width of the floating sidebar, kept apart from the docked width.
   */
  floatingExtensionSidebarWidth: number;
  /**
   * Set the width of the floating sidebar.
   */
  setFloatingExtensionSidebarWidth: (width: number) => void;
  /**
   * The width of `pluginId`'s floating sidebar: each plugin floats in a window of its own.
   */
  floatingWidthOf: (pluginId: string) => number;
  /**
   * Set the width of `pluginId`'s floating sidebar.
   */
  setFloatingWidthOf: (pluginId: string, width: number) => void;
  /**
   * The heights the Assistant's floating sidebar lets core resize it between, or `null` while it lets core resize
   * none: core then shows no top or corner handle. `floatingHeightOptionsOf` gives any plugin's.
   */
  floatingHeightOptions: FloatingExtensionSidebarHeightOptions | null;
  /**
   * The Assistant's floating height once the user resized it, within `floatingHeightOptions` and the window;
   * `undefined` before, or while it lets core resize none, and its own height applies. `floatingHeightOf` gives any
   * plugin's.
   */
  floatingExtensionSidebarHeight: number | undefined;
  /** Set the Assistant's floating height; `undefined` goes back to its own. */
  setFloatingExtensionSidebarHeight: (height: number | undefined) => void;
  /** The heights `pluginId`'s floating sidebar lets core resize it between; see `floatingHeightOptions`. */
  floatingHeightOptionsOf: (pluginId: string) => FloatingExtensionSidebarHeightOptions | null;
  /** `pluginId`'s floating height once the user resized it; see `floatingExtensionSidebarHeight`. */
  floatingHeightOf: (pluginId: string) => number | undefined;
  /** Set `pluginId`'s floating height; `undefined` goes back to its own. */
  setFloatingHeightOf: (pluginId: string, height: number | undefined) => void;
  /**
   * How the open sidebar is laid out. `floating` takes no width from the page; the container and the
   * extension component stay mounted when this changes.
   */
  presentation: ExtensionSidebarPresentation;
  /**
   * Which edge of the page the sidebar docks on. Only applies while `presentation` is `docked`.
   */
  dockSide: ExtensionSidebarDockSide;
  /**
   * The open sidebar floats but a page holds it hidden (see `useHoldFloatingExtensionSidebar`): it stays mounted,
   * not shown, and reads as closed to the toolbar, so opening it shows it.
   */
  floatingHidden: boolean;

  props?: Record<string, unknown>;
};

const ExtensionSidebarContext = createContext<ExtensionSidebarContextType>({
  isOpen: false,
  slots: [],
  hiddenSlots: [],
  dockedComponentId: undefined,
  setDockedComponentId: () => {},
  isComponentOpen: () => false,
  openComponent: () => {},
  closeComponent: () => {},
  availableComponents: new Map(),
  extensionSidebarWidth: DEFAULT_EXTENSION_SIDEBAR_WIDTH,
  setExtensionSidebarWidth: () => {},
  extensionSidebarLeftWidth: DEFAULT_EXTENSION_SIDEBAR_WIDTH,
  setExtensionSidebarLeftWidth: () => {},
  extensionSidebarHeight: DEFAULT_EXTENSION_SIDEBAR_HEIGHT,
  setExtensionSidebarHeight: () => {},
  floatingExtensionSidebarWidth: DEFAULT_FLOATING_EXTENSION_SIDEBAR_WIDTH,
  floatingWidthOf: () => DEFAULT_FLOATING_EXTENSION_SIDEBAR_WIDTH,
  setFloatingWidthOf: () => {},
  setFloatingExtensionSidebarWidth: () => {},
  floatingHeightOptions: null,
  floatingExtensionSidebarHeight: undefined,
  floatingHeightOptionsOf: () => null,
  floatingHeightOf: () => undefined,
  setFloatingHeightOf: () => {},
  setFloatingExtensionSidebarHeight: () => {},
  presentation: 'docked',
  dockSide: 'right',
  floatingHidden: false,
});

export function useExtensionSidebarContext() {
  return useContext(ExtensionSidebarContext);
}

/**
 * While `active`, holds a floating sidebar hidden: for a page whose own Assistant prompt stands in for it. Opening
 * the sidebar, including the page handing its prompt to the Assistant, releases the hold and shows it.
 */
export function useHoldFloatingExtensionSidebar(active: boolean): void {
  useEffect(() => (active ? holdFloatingExtensionSidebar() : undefined), [active]);
}

interface ExtensionSidebarContextProps {
  children: ReactNode;
}

type OpenComponent = { componentId: string; props?: Record<string, unknown> };

interface SlotLimits {
  /** More than one sidebar may be open: `grafana.extensionSidebarMultiple`, with floating's and placements' flags. */
  multiple: boolean;
  /** The window fits two docked sidebars beside the page. */
  wide: boolean;
}

const MAX_OPEN_EXTENSION_SIDEBARS = 2;

/**
 * Which of `open` (oldest first) stay open, given where each would show: the newest wins its edge, each floating
 * sidebar takes no edge, at most two stay, and only one docks while the window is narrow. One stays while only one
 * may be open, as it always did.
 */
function keepOpenComponents(
  open: OpenComponent[],
  placementOf: (componentId: string) => ExtensionSidebarPlacement,
  { multiple, wide }: SlotLimits
): OpenComponent[] {
  const limit = multiple ? MAX_OPEN_EXTENSION_SIDEBARS : 1;
  const kept: OpenComponent[] = [];
  const taken = new Set<string>();
  let docked = 0;
  for (let index = open.length - 1; index >= 0 && kept.length < limit; index--) {
    const component = open[index];
    const placement = placementOf(component.componentId);
    // Each plugin floats in a window of its own, so floating sidebars never take each other's place.
    const edge = placement === 'floating' ? `floating:${component.componentId}` : placement;
    if (taken.has(edge) || (placement !== 'floating' && !wide && docked > 0)) {
      continue;
    }
    taken.add(edge);
    if (placement !== 'floating') {
      docked++;
    }
    kept.unshift(component);
  }
  return kept;
}

export const ExtensionSidebarContextProvider = ({ children }: ExtensionSidebarContextProps) => {
  const floatingOverridden = useSyncExternalStore(
    subscribeToExtensionSidebarPresentation,
    isExtensionSidebarFloatingOverridden
  );
  // Turning the flag off docks a sidebar the user floated; the override (Composer) floats it regardless.
  const canFloat = useFlagGrafanaExtensionSidebarFloating();
  // The left and bottom docks need their own flag on top of floating's.
  const canPlace = useFlagGrafanaExtensionSidebarPlacements() && canFloat;
  // Two open at once need a flag of their own on top of those two.
  const canHaveMultiple = useFlagGrafanaExtensionSidebarMultiple() && canPlace;
  const floatingHeld = useSyncExternalStore(subscribeToExtensionSidebarPresentation, isFloatingExtensionSidebarHeld);
  // Any plugin's side changing can move one sidebar onto another's edge.
  const layoutVersion = useSyncExternalStore(subscribeToExtensionSidebarPresentation, getExtensionSidebarLayoutVersion);
  const wide = useMediaQueryMinWidth('xl');
  const [extensionSidebarWidth, setExtensionSidebarWidth] = useLocalStorage(
    EXTENSION_SIDEBAR_WIDTH_LOCAL_STORAGE_KEY,
    DEFAULT_EXTENSION_SIDEBAR_WIDTH
  );
  // Each side keeps its own width. Only a resize of a left dock, or a fit to the shared bound, saves this key, so a
  // page that never docks on the left writes nothing for it.
  const [storedLeftWidth, setStoredLeftWidth] = useState<number | undefined>(() => {
    const stored: unknown = store.getObject(EXTENSION_SIDEBAR_LEFT_WIDTH_LOCAL_STORAGE_KEY);
    return typeof stored === 'number' ? stored : undefined;
  });
  const extensionSidebarLeftWidth = storedLeftWidth ?? DEFAULT_EXTENSION_SIDEBAR_WIDTH;
  const setExtensionSidebarLeftWidth = useCallback((width: number) => {
    setStoredLeftWidth(width);
    store.setObject(EXTENSION_SIDEBAR_LEFT_WIDTH_LOCAL_STORAGE_KEY, width);
  }, []);
  const [floatingExtensionSidebarWidth, setFloatingExtensionSidebarWidth] = useLocalStorage(
    FLOATING_EXTENSION_SIDEBAR_WIDTH_LOCAL_STORAGE_KEY,
    DEFAULT_FLOATING_EXTENSION_SIDEBAR_WIDTH
  );
  // Every plugin but the Assistant keeps its floating width under its own key.
  const [otherFloatingWidths, setOtherFloatingWidths] = useState<Record<string, number>>({});
  const floatingWidthOf = useCallback(
    (pluginId: string) => {
      const key = getFloatingStorageKey(FLOATING_EXTENSION_SIDEBAR_WIDTH_LOCAL_STORAGE_KEY, pluginId);
      if (key === FLOATING_EXTENSION_SIDEBAR_WIDTH_LOCAL_STORAGE_KEY) {
        return clampFloatingWidth(floatingExtensionSidebarWidth);
      }
      const stored: unknown = otherFloatingWidths[pluginId] ?? store.getObject(key);
      return clampFloatingWidth(typeof stored === 'number' ? stored : undefined);
    },
    [floatingExtensionSidebarWidth, otherFloatingWidths]
  );
  const setFloatingWidthOf = useCallback(
    (pluginId: string, width: number) => {
      const key = getFloatingStorageKey(FLOATING_EXTENSION_SIDEBAR_WIDTH_LOCAL_STORAGE_KEY, pluginId);
      if (key === FLOATING_EXTENSION_SIDEBAR_WIDTH_LOCAL_STORAGE_KEY) {
        setFloatingExtensionSidebarWidth(width);
        return;
      }
      store.setObject(key, width);
      setOtherFloatingWidths((widths) => ({ ...widths, [pluginId]: width }));
    },
    [setFloatingExtensionSidebarWidth]
  );
  const [extensionSidebarHeight, setExtensionSidebarHeight] = useLocalStorage(
    EXTENSION_SIDEBAR_HEIGHT_LOCAL_STORAGE_KEY,
    DEFAULT_EXTENSION_SIDEBAR_HEIGHT
  );
  // Absent until the user resizes the floating height, so the extension's own height applies until then.
  const [storedFloatingHeight, setStoredFloatingHeight, removeStoredFloatingHeight] = useLocalStorage<number>(
    FLOATING_EXTENSION_SIDEBAR_HEIGHT_LOCAL_STORAGE_KEY
  );
  const floatingHeightOptions = useSyncExternalStore(
    subscribeToExtensionSidebarPresentation,
    getFloatingExtensionSidebarHeightOptions
  );
  // The bottom dock's limit follows the window, so shrinking it never leaves the page less than half.
  const { height: windowHeight } = useWindowSize();
  // Every plugin but the Assistant keeps its floating height under its own key, and declares its own heights.
  const [otherFloatingHeights, setOtherFloatingHeights] = useState<Record<string, number | undefined>>({});
  const floatingHeightOptionsOf = useCallback(
    (pluginId: string) => getFloatingExtensionSidebarHeightOptions(pluginId),
    // The layout version changes whenever a plugin declares its heights.
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [layoutVersion]
  );
  const floatingHeightOf = useCallback(
    (pluginId: string): number | undefined => {
      const options = getFloatingExtensionSidebarHeightOptions(pluginId);
      const key = getFloatingStorageKey(FLOATING_EXTENSION_SIDEBAR_HEIGHT_LOCAL_STORAGE_KEY, pluginId);
      const stored: unknown =
        key === FLOATING_EXTENSION_SIDEBAR_HEIGHT_LOCAL_STORAGE_KEY
          ? storedFloatingHeight
          : pluginId in otherFloatingHeights
            ? otherFloatingHeights[pluginId]
            : store.getObject(key);
      return options && typeof stored === 'number'
        ? Math.min(Math.max(stored, options.minHeight), getMaxFloatingExtensionSidebarHeight(windowHeight))
        : undefined;
    },
    // The layout version changes whenever a plugin declares its heights.
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [storedFloatingHeight, otherFloatingHeights, windowHeight, layoutVersion]
  );
  const setFloatingHeightOf = useCallback(
    (pluginId: string, height: number | undefined) => {
      const key = getFloatingStorageKey(FLOATING_EXTENSION_SIDEBAR_HEIGHT_LOCAL_STORAGE_KEY, pluginId);
      if (key === FLOATING_EXTENSION_SIDEBAR_HEIGHT_LOCAL_STORAGE_KEY) {
        if (height === undefined) {
          removeStoredFloatingHeight();
        } else {
          setStoredFloatingHeight(height);
        }
        return;
      }
      if (height === undefined) {
        store.delete(key);
      } else {
        store.setObject(key, height);
      }
      setOtherFloatingHeights((heights) => ({ ...heights, [pluginId]: height }));
    },
    [removeStoredFloatingHeight, setStoredFloatingHeight]
  );

  const [currentPath, setCurrentPath] = useState(locationService.getLocation().pathname);

  useEffect(() => {
    const subscription = locationService.getLocationObservable().subscribe((location) => {
      setCurrentPath(location.pathname);
    });

    return () => {
      subscription.unsubscribe();
    };
  }, []);

  // these links are needed to conditionally render the extension component
  // that means, a plugin would need to register both, a link and a component to
  // `grafana/extension-sidebar/v0-alpha` and the link's `configure` method would control
  // whether the component is rendered or not
  const { links, isLoading: isPluginLinksLoading } = usePluginLinks({
    extensionPointId: PluginExtensionPoints.ExtensionSidebar,
    context: {
      path: currentPath,
    },
  });

  const { loading: isExtensionPointPluginMetaLoading, value: pluginMap } = useAsync(() =>
    getExtensionPointPluginMeta(PluginExtensionPoints.ExtensionSidebar)
  );

  const isLoading = useMemo(
    () => isPluginLinksLoading || isExtensionPointPluginMetaLoading,
    [isPluginLinksLoading, isExtensionPointPluginMetaLoading]
  );

  // get all components for this extension point, but only for the permitted plugins
  // if the extension sidebar is not enabled, we will return an empty map
  const availableComponents = useMemo(
    () =>
      new Map(
        Array.from(pluginMap?.entries() || []).filter(
          ([pluginId, pluginMeta]) =>
            PERMITTED_EXTENSION_SIDEBAR_PLUGINS.includes(pluginId) &&
            links.some(
              (link) =>
                link.pluginId === pluginId &&
                pluginMeta.addedComponents.some((component) => component.title === link.title)
            )
        )
      ),
    [links, pluginMap]
  );

  const presentationOf = useCallback(
    (pluginId: string | undefined): ExtensionSidebarPresentation =>
      resolveExtensionSidebarPresentation(
        getRequestedExtensionSidebarPresentation(pluginId),
        canFloat,
        pluginId,
        floatingOverridden
      ),
    // The layout version stands for every plugin's requested layout.
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [canFloat, floatingOverridden, layoutVersion]
  );
  const placementOf = useCallback(
    (componentId: string): ExtensionSidebarPlacement => {
      const pluginId = getComponentMetaFromComponentId(componentId)?.pluginId;
      if (presentationOf(pluginId) === 'floating') {
        return 'floating';
      }
      return resolveExtensionSidebarDockSide(getRequestedExtensionSidebarDockSide(pluginId), canPlace, pluginId);
    },
    // The layout version stands for every plugin's requested side.
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [presentationOf, canPlace, layoutVersion]
  );
  const limits = useMemo<SlotLimits>(() => ({ multiple: canHaveMultiple, wide }), [canHaveMultiple, wide]);

  // What the user has open, oldest first, restored from the last page. A stored list that opening could not have
  // produced (more than two, or two for one edge) closes the older ones, as opening would. What shows is worked out
  // from it below.
  const [openComponents, setOpenState] = useState<OpenComponent[]>(() =>
    keepOpenComponents(
      getStoredOpenExtensionSidebarComponentIds(canHaveMultiple).map((componentId) => ({ componentId })),
      placementOf,
      { multiple: canHaveMultiple, wide: true }
    )
  );
  // Every change goes through the latest list, which a render has not seen yet when two things open in the same turn.
  const latestOpen = useRef(openComponents);
  const setOpenComponents = useCallback((update: (open: OpenComponent[]) => OpenComponent[]) => {
    const next = update(latestOpen.current);
    if (next !== latestOpen.current) {
      latestOpen.current = next;
      setOpenState(next);
    }
  }, []);

  // What shows: the open components, within the limits. A narrow window hides a second docked sidebar rather
  // than closing it; it shows again once the window is wide enough.
  const shownComponents = useMemo(
    () => keepOpenComponents(openComponents, placementOf, limits),
    [openComponents, placementOf, limits]
  );

  // Docks each in order as it would opening now: opposite another docked one only while that one is open too, so one
  // whose neighbour is not open does not keep the edge it took beside it.
  const dockAsOpened = useCallback(
    (components: OpenComponent[]) => {
      const placed: OpenComponent[] = [];
      components.forEach((component) => {
        assignAutomaticDockSide(component.componentId, placed, presentationOf, limits);
        placed.push(component);
      });
    },
    [presentationOf, limits]
  );

  // Once the plugin links have loaded, an open component its plugin no longer offers closes. A restored list may hold
  // some that are gone; what stays is docked as it would be opening now, once.
  const restoredDocked = useRef(false);
  useEffect(() => {
    if (isLoading) {
      return;
    }
    const open = latestOpen.current;
    const offered = open.filter(({ componentId }) => {
      const meta = getComponentMetaFromComponentId(componentId);
      return (
        meta !== undefined &&
        (availableComponents.get(meta.pluginId)?.addedComponents.some((c) => c.title === meta.componentTitle) ?? false)
      );
    });
    if (offered.length !== open.length) {
      if (!restoredDocked.current) {
        dockAsOpened(offered);
      }
      setOpenComponents(() => offered);
    }
    restoredDocked.current = true;
  }, [isLoading, availableComponents, setOpenComponents, dockAsOpened]);

  // What is open is what the layout allows: a sidebar that loses its edge, by a move, the floating override ending or a
  // flag, closes as one opened onto a held edge does. The newest wins, and one just moved counts as the newest, in
  // order as well as in number. The move may come from outside React (the menu, a shortcut, a drag, the plugin); the
  // layout version brings it here.
  const settle = useCallback(
    (open: OpenComponent[], movedPluginId?: string) => {
      const isMoved = ({ componentId }: OpenComponent) =>
        getComponentMetaFromComponentId(componentId)?.pluginId === movedPluginId;
      const kept = keepOpenComponents([...open.filter((c) => !isMoved(c)), ...open.filter(isMoved)], placementOf, {
        multiple: limits.multiple,
        wide: true,
      });
      return kept.length === open.length && kept.every((component, index) => component === open[index]) ? open : kept;
    },
    [placementOf, limits.multiple]
  );
  // A move is settled while rendering, so nothing that reads the list sees the sidebar that moved as older for a render.
  const [settledVersion, setSettledVersion] = useState(layoutVersion);
  if (settledVersion !== layoutVersion) {
    setSettledVersion(layoutVersion);
    // A move counts if it began since the last settle, however many layout changes it made.
    const moved = getLastMovedExtensionSidebarPlugin();
    const settled = settle(openComponents, moved && moved.version > settledVersion ? moved.pluginId : undefined);
    if (settled !== openComponents) {
      setOpenState(settled);
    }
  }
  // What a change reads is what was last rendered.
  useLayoutEffect(() => {
    latestOpen.current = openComponents;
  }, [openComponents]);
  // The restored sidebars dock as they would opening now.
  useLayoutEffect(() => {
    dockAsOpened(latestOpen.current);
    // Once, with the list as it was restored.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);
  useEffect(() => {
    setOpenComponents((open) => settle(open));
  }, [settle, setOpenComponents]);

  const toSlots = useCallback(
    (components: OpenComponent[]) =>
      components.flatMap(({ componentId, props }): ExtensionSidebarSlot[] => {
        const meta = getComponentMetaFromComponentId(componentId);
        if (!meta) {
          return [];
        }
        const presentation = presentationOf(meta.pluginId);
        return [
          {
            componentId,
            pluginId: meta.pluginId,
            presentation,
            dockSide: resolveExtensionSidebarDockSide(
              getRequestedExtensionSidebarDockSide(meta.pluginId),
              canPlace,
              meta.pluginId
            ),
            floatingHidden: presentation === 'floating' && floatingHeld && isHeldByFloatingHolds(meta.pluginId),
            props,
          },
        ];
      }),
    // The layout version stands for every plugin's requested side.
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [presentationOf, canPlace, floatingHeld, layoutVersion]
  );
  const slots = useMemo(() => toSlots(shownComponents), [toSlots, shownComponents]);
  // Open but hidden by a narrow window: they stay mounted, so they keep their state and show again as they were.
  const hiddenSlots = useMemo(
    () => toSlots(openComponents.filter((component) => !shownComponents.includes(component))),
    [toSlots, openComponents, shownComponents]
  );
  const lastSlot = slots[slots.length - 1];

  const openComponent = useCallback(
    (componentId: string, props?: Record<string, unknown>) => {
      // Opening the Assistant shows it when a page holds it hidden; another plugin opening leaves the hold alone.
      if (isHeldByFloatingHolds(getComponentMetaFromComponentId(componentId)?.pluginId)) {
        releaseFloatingExtensionSidebarHolds();
      }
      // Opening never closes another docked sidebar: a plugin whose edge is held opens on the opposite one. What is
      // held comes from the latest list, so a second open in the same turn sees the first.
      assignAutomaticDockSide(
        componentId,
        keepOpenComponents(latestOpen.current, placementOf, limits),
        presentationOf,
        limits
      );
      // It takes over its edge; the window's width only decides what shows.
      setOpenComponents((open) =>
        keepOpenComponents(
          [...open.filter((component) => component.componentId !== componentId), { componentId, props }],
          placementOf,
          { multiple: limits.multiple, wide: true }
        )
      );
    },
    [placementOf, presentationOf, limits, setOpenComponents]
  );

  const closeComponent = useCallback(
    (componentId: string) => {
      setOpenComponents((open) => {
        const rest = open.filter((component) => component.componentId !== componentId);
        return rest.length === open.length ? open : rest;
      });
    },
    [setOpenComponents]
  );

  const closeAll = useCallback(() => setOpenComponents((open) => (open.length === 0 ? open : [])), [setOpenComponents]);

  const closePlugin = useCallback(
    (pluginId: string) => {
      setOpenComponents((open) => {
        const rest = open.filter(
          (component) => getComponentMetaFromComponentId(component.componentId)?.pluginId !== pluginId
        );
        return rest.length === open.length ? open : rest;
      });
    },
    [setOpenComponents]
  );

  // A sidebar a narrow window hides is still open.
  const isComponentOpen = useCallback(
    (componentId: string) => openComponents.some((component) => component.componentId === componentId),
    [openComponents]
  );

  useEffect(() => {
    // handler to open the extension sidebar from plugins. this is done with the `helpers.openSidebar` function
    const openSidebarHandler = (event: OpenExtensionSidebarEvent) => {
      if (
        event.payload.pluginId &&
        event.payload.componentTitle &&
        PERMITTED_EXTENSION_SIDEBAR_PLUGINS.includes(event.payload.pluginId) &&
        availableComponents
          .get(event.payload.pluginId)
          ?.addedComponents.some((component) => component.title === event.payload.componentTitle)
      ) {
        openComponent(
          JSON.stringify({ pluginId: event.payload.pluginId, componentTitle: event.payload.componentTitle }),
          event.payload.props
        );
      }
    };

    // A plugin closes its own sidebar; an older one, without saying which, closes every open sidebar. While only one
    // may be open the name is ignored, as it always was: the close shuts the one that is open.
    const closeSidebarHandler = (event: CloseExtensionSidebarEvent) => {
      const pluginId = event.payload?.pluginId;
      if (limits.multiple && typeof pluginId === 'string') {
        closePlugin(pluginId);
      } else {
        closeAll();
      }
    };

    const toggleSidebarHandler = (event: ToggleExtensionSidebarEvent) => {
      const componentId = JSON.stringify({
        pluginId: event.payload.pluginId,
        componentTitle: event.payload.componentTitle,
      });
      const slot = slots.find((candidate) => candidate.componentId === componentId);
      // Open but held hidden, it reads as closed, so a toggle shows it.
      if (slot && !slot.floatingHidden) {
        closeComponent(componentId);
      } else {
        openSidebarHandler(event);
      }
    };

    const openSubscription = getAppEvents().subscribe(OpenExtensionSidebarEvent, openSidebarHandler);
    const closeSubscription = getAppEvents().subscribe(CloseExtensionSidebarEvent, closeSidebarHandler);
    const toggleSubscription = getAppEvents().subscribe(ToggleExtensionSidebarEvent, toggleSidebarHandler);
    return () => {
      openSubscription.unsubscribe();
      closeSubscription.unsubscribe();
      toggleSubscription.unsubscribe();
    };
  }, [openComponent, closeComponent, closePlugin, closeAll, availableComponents, slots, limits.multiple]);

  // Closing a sidebar, or replacing its component, ends what lived in it (a Composer session). A narrow window hiding
  // one does not close it.
  const openComponentIds = useRef(openComponents.map((component) => component.componentId));
  useEffect(() => {
    const previous = openComponentIds.current;
    const current = openComponents.map((component) => component.componentId);
    openComponentIds.current = current;
    previous
      .filter((componentId) => !current.includes(componentId))
      .forEach((componentId) => notifyExtensionSidebarClosed(getComponentMetaFromComponentId(componentId)?.pluginId));
  }, [openComponents]);

  // Reports each sidebar that opens or closes, and saves what is open, once the plugin links have loaded.
  const reportedComponentIds = useRef<string[] | undefined>(undefined);
  useEffect(() => {
    if (isLoading) {
      return;
    }
    const current = openComponents.map((component) => component.componentId);
    const restored = reportedComponentIds.current === undefined;
    const previous = reportedComponentIds.current ?? getStoredOpenExtensionSidebarComponentIds(canHaveMultiple);
    reportedComponentIds.current = current;
    const report = (componentId: string, opened: boolean) => {
      const componentMeta = getComponentMetaFromComponentId(componentId);
      const pluginId = componentMeta?.pluginId;
      reportInteraction('grafana_extension_sidebar_changed', {
        opened,
        componentTitle: componentMeta?.componentTitle,
        pluginId,
        fromLocalstorage: restored && opened,
        // Read here rather than from state, so a layout switch alone does not report an open or close.
        presentation: getEffectiveExtensionSidebarPresentation(pluginId),
        // Where it opened or closed: `presentation` alone does not say which edge a docked sidebar was on.
        placement: getExtensionSidebarPlacement(pluginId),
      });
    };
    current.filter((id) => restored || !previous.includes(id)).forEach((id) => report(id, true));
    previous.filter((id) => !current.includes(id)).forEach((id) => report(id, false));
    // What the user has open is saved.
    storeOpenExtensionSidebarComponentIds(current, canHaveMultiple);
  }, [openComponents, isLoading, canHaveMultiple]);

  return (
    <ExtensionSidebarContext.Provider
      value={{
        isOpen: lastSlot !== undefined,
        slots,
        hiddenSlots,
        dockedComponentId: lastSlot?.componentId,
        setDockedComponentId: (componentId) => (componentId === undefined ? closeAll() : openComponent(componentId)),
        isComponentOpen,
        openComponent,
        closeComponent,
        availableComponents,
        extensionSidebarWidth: clampDockedWidth(extensionSidebarWidth),
        setExtensionSidebarWidth,
        extensionSidebarLeftWidth: clampDockedWidth(extensionSidebarLeftWidth),
        setExtensionSidebarLeftWidth,
        extensionSidebarHeight: Math.min(
          Math.max(extensionSidebarHeight ?? DEFAULT_EXTENSION_SIDEBAR_HEIGHT, MIN_EXTENSION_SIDEBAR_HEIGHT),
          getMaxExtensionSidebarHeight(windowHeight)
        ),
        setExtensionSidebarHeight,
        floatingExtensionSidebarWidth: clampFloatingWidth(floatingExtensionSidebarWidth),
        setFloatingExtensionSidebarWidth,
        floatingWidthOf,
        setFloatingWidthOf,
        floatingHeightOptions,
        floatingExtensionSidebarHeight: floatingHeightOf(ASSISTANT_APP_ID),
        setFloatingExtensionSidebarHeight: (height) => setFloatingHeightOf(ASSISTANT_APP_ID, height),
        floatingHeightOptionsOf,
        floatingHeightOf,
        setFloatingHeightOf,
        presentation: lastSlot?.presentation ?? 'docked',
        dockSide: lastSlot?.dockSide ?? 'right',
        floatingHidden: lastSlot?.floatingHidden ?? false,
        props: lastSlot?.props,
      }}
    >
      {openComponents.map(({ componentId }) => (
        <FloatingHeightOwner key={componentId} componentId={componentId} />
      ))}
      {children}
    </ExtensionSidebarContext.Provider>
  );
};

/** The edge opposite `side`, where a second docked sidebar opens: across the page, or beside a bottom dock. */
const OPPOSITE_DOCK_SIDE: Record<ExtensionSidebarDockSide, ExtensionSidebarDockSide> = {
  left: 'right',
  right: 'left',
  bottom: 'right',
};

/**
 * Sets where `componentId`'s plugin docks as it opens: opposite the other docked sidebar when that one holds the edge
 * it prefers (the one the user last picked, else the right), else that preferred edge. Moving a sidebar onto another's
 * edge still takes it over; opening one never does.
 */
function assignAutomaticDockSide(
  componentId: string,
  shown: OpenComponent[],
  presentationOf: (pluginId: string | undefined) => ExtensionSidebarPresentation,
  { multiple }: SlotLimits
): void {
  const pluginId = getComponentMetaFromComponentId(componentId)?.pluginId;
  if (
    !pluginId ||
    !multiple ||
    !canChooseExtensionSidebarDockSide(pluginId) ||
    presentationOf(pluginId) === 'floating'
  ) {
    return;
  }
  const otherSides = shown.flatMap((component): ExtensionSidebarDockSide[] => {
    const otherPluginId = getComponentMetaFromComponentId(component.componentId)?.pluginId;
    if (!otherPluginId || otherPluginId === pluginId || presentationOf(otherPluginId) === 'floating') {
      return [];
    }
    return [getRequestedExtensionSidebarDockSide(otherPluginId)];
  });
  const preferred = getPreferredExtensionSidebarDockSide(pluginId);
  const opposite = OPPOSITE_DOCK_SIDE[preferred];
  // Opposite the other sidebar, unless that edge is held too (two docked already, so one closes as before).
  const openOn = otherSides.includes(preferred) && !otherSides.includes(opposite) ? opposite : undefined;
  setAutomaticExtensionSidebarDockSide(pluginId, openOn);
}

/**
 * Owns the floating heights an open component's plugin declared: they were that component's, so they go when it
 * closes or another component of the plugin replaces it. A layout cleanup runs before the next component's effects,
 * where it declares its own, so clearing here never drops that declaration; another plugin's are never touched.
 */
function FloatingHeightOwner({ componentId }: { componentId: string }) {
  const pluginId = getComponentMetaFromComponentId(componentId)?.pluginId;
  useLayoutEffect(
    () => () => {
      if (pluginId) {
        setFloatingExtensionSidebarHeightOptions(null, pluginId);
      }
    },
    [pluginId]
  );
  return null;
}

function clampFloatingWidth(width: number | undefined): number {
  return Math.min(
    Math.max(width ?? DEFAULT_FLOATING_EXTENSION_SIDEBAR_WIDTH, MIN_FLOATING_EXTENSION_SIDEBAR_WIDTH),
    MAX_FLOATING_EXTENSION_SIDEBAR_WIDTH
  );
}

function clampDockedWidth(width: number | undefined): number {
  return Math.min(
    Math.max(width ?? DEFAULT_EXTENSION_SIDEBAR_WIDTH, MIN_EXTENSION_SIDEBAR_WIDTH),
    MAX_EXTENSION_SIDEBAR_WIDTH
  );
}

// The interactive learning plugin ID is transitioning from grafana-grafanadocsplugin-app to grafana-pathfinder-app.
// Support both until that migration is complete.
// Prioritize the new plugin ID (grafana-pathfinder-app).
export function getInteractiveLearningPluginId(availableComponents: ExtensionPointPluginMeta): string | undefined {
  if (availableComponents.has('grafana-pathfinder-app')) {
    return 'grafana-pathfinder-app';
  }

  if (availableComponents.has('grafana-grafanadocsplugin-app')) {
    return 'grafana-grafanadocsplugin-app';
  }

  return undefined;
}
