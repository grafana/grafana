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
  useFlagGrafanaExtensionSidebarPlacements,
} from '@grafana/runtime/internal';
import { ASSISTANT_APP_ID } from 'app/core/appPluginIds';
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
  type ExtensionSidebarDockSide,
  type ExtensionSidebarPresentation,
  type FloatingExtensionSidebarHeightOptions,
  getEffectiveExtensionSidebarPresentation,
  getExtensionSidebarLayoutVersion,
  getExtensionSidebarPlacement,
  getFloatingExtensionSidebarHeightOptions,
  getRequestedExtensionSidebarDockSide,
  getFloatingStorageKey,
  getRequestedExtensionSidebarPresentation,
  isHeldByFloatingHolds,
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
  EXTENSION_SIDEBAR_DOCKED_LOCAL_STORAGE_KEY,
  getComponentMetaFromComponentId,
  getStoredOpenExtensionSidebarComponentIds,
} from './extensionSidebarUtils';

const EXTENSION_SIDEBAR_WIDTH_LOCAL_STORAGE_KEY = 'grafana.navigation.extensionSidebarWidth';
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
  dockedComponentId: undefined,
  setDockedComponentId: () => {},
  isComponentOpen: () => false,
  openComponent: () => {},
  closeComponent: () => {},
  availableComponents: new Map(),
  extensionSidebarWidth: DEFAULT_EXTENSION_SIDEBAR_WIDTH,
  setExtensionSidebarWidth: () => {},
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

export const ExtensionSidebarContextProvider = ({ children }: ExtensionSidebarContextProps) => {
  const floatingOverridden = useSyncExternalStore(
    subscribeToExtensionSidebarPresentation,
    isExtensionSidebarFloatingOverridden
  );
  // Turning the flag off docks a sidebar the user floated; the override (Composer) floats it regardless.
  const canFloat = useFlagGrafanaExtensionSidebarFloating();
  // The left and bottom docks need their own flag on top of floating's.
  const canPlace = useFlagGrafanaExtensionSidebarPlacements() && canFloat;
  const floatingHeld = useSyncExternalStore(subscribeToExtensionSidebarPresentation, isFloatingExtensionSidebarHeld);
  // Any plugin's side changing can move one sidebar onto another's edge.
  const layoutVersion = useSyncExternalStore(subscribeToExtensionSidebarPresentation, getExtensionSidebarLayoutVersion);
  const [extensionSidebarWidth, setExtensionSidebarWidth] = useLocalStorage(
    EXTENSION_SIDEBAR_WIDTH_LOCAL_STORAGE_KEY,
    DEFAULT_EXTENSION_SIDEBAR_WIDTH
  );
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
  // What is open: the component the page last had docked, if its plugin still offers it. At most one is.
  const [openComponents, setOpenComponents] = useState<OpenComponent[]>(() =>
    getStoredOpenExtensionSidebarComponentIds(false).map((componentId) => ({ componentId }))
  );

  // Once the plugin links have loaded, an open component its plugin no longer offers closes.
  useEffect(() => {
    if (isLoading) {
      return;
    }
    setOpenComponents((open) => {
      const offered = open.filter(({ componentId }) => {
        const meta = getComponentMetaFromComponentId(componentId);
        return (
          meta !== undefined &&
          (availableComponents.get(meta.pluginId)?.addedComponents.some((c) => c.title === meta.componentTitle) ??
            false)
        );
      });
      return offered.length === open.length ? open : offered;
    });
  }, [isLoading, availableComponents]);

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
  const slots = useMemo(() => toSlots(openComponents), [toSlots, openComponents]);
  const lastSlot = slots[slots.length - 1];

  const openComponent = useCallback((componentId: string, props?: Record<string, unknown>) => {
    // Opening the Assistant shows it when a page holds it hidden; another plugin opening leaves the hold alone.
    if (isHeldByFloatingHolds(getComponentMetaFromComponentId(componentId)?.pluginId)) {
      releaseFloatingExtensionSidebarHolds();
    }
    setOpenComponents([{ componentId, props }]);
  }, []);

  const closeComponent = useCallback((componentId: string) => {
    setOpenComponents((open) => {
      const rest = open.filter((component) => component.componentId !== componentId);
      return rest.length === open.length ? open : rest;
    });
  }, []);

  const closeAll = useCallback(() => setOpenComponents((open) => (open.length === 0 ? open : [])), []);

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

    // Any plugin's close shuts the sidebar that is open.
    const closeSidebarHandler = () => {
      closeAll();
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
  }, [openComponent, closeComponent, closeAll, availableComponents, slots]);

  // Closing a sidebar, or replacing its component, ends what lived in it (a Composer session).
  const openComponentIds = useRef(openComponents.map((component) => component.componentId));
  useEffect(() => {
    const previous = openComponentIds.current;
    const current = openComponents.map((component) => component.componentId);
    openComponentIds.current = current;
    previous
      .filter((componentId) => !current.includes(componentId))
      .forEach((componentId) => notifyExtensionSidebarClosed(getComponentMetaFromComponentId(componentId)?.pluginId));
  }, [openComponents]);

  // Reports the sidebar that opens or closes, and saves the open one, once the plugin links have loaded.
  const dockedComponentId = lastSlot?.componentId;
  useEffect(() => {
    if (isLoading) {
      return;
    }
    const componentMeta = getComponentMetaFromComponentId(dockedComponentId ?? '');
    const storedComponentId = store.get(EXTENSION_SIDEBAR_DOCKED_LOCAL_STORAGE_KEY);
    const storedComponentMeta = getComponentMetaFromComponentId(storedComponentId ?? '');
    const opened = dockedComponentId !== undefined;
    // we either want to track opened events, or closed events when we have a previous component
    if (opened || storedComponentMeta) {
      const pluginId = (opened ? componentMeta : storedComponentMeta)?.pluginId;
      reportInteraction('grafana_extension_sidebar_changed', {
        opened,
        componentTitle: (opened ? componentMeta : storedComponentMeta)?.componentTitle,
        pluginId,
        fromLocalstorage: storedComponentId === dockedComponentId,
        // Read here rather than from state, so a layout switch alone does not report an open or close.
        presentation: getEffectiveExtensionSidebarPresentation(pluginId),
        // Where it opened or closed: `presentation` alone does not say which edge a docked sidebar was on.
        placement: getExtensionSidebarPlacement(pluginId),
      });
    }
    if (dockedComponentId) {
      store.set(EXTENSION_SIDEBAR_DOCKED_LOCAL_STORAGE_KEY, dockedComponentId);
    } else {
      store.delete(EXTENSION_SIDEBAR_DOCKED_LOCAL_STORAGE_KEY);
    }
  }, [dockedComponentId, isLoading]);

  return (
    <ExtensionSidebarContext.Provider
      value={{
        isOpen: lastSlot !== undefined,
        slots,
        dockedComponentId: lastSlot?.componentId,
        setDockedComponentId: (componentId) => (componentId === undefined ? closeAll() : openComponent(componentId)),
        isComponentOpen,
        openComponent,
        closeComponent,
        availableComponents,
        extensionSidebarWidth: clampDockedWidth(extensionSidebarWidth),
        setExtensionSidebarWidth,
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
