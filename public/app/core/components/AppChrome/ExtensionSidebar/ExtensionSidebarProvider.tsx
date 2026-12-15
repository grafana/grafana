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
  getExtensionSidebarPlacement,
  getFloatingExtensionSidebarHeightOptions,
  getRequestedExtensionSidebarDockSide,
  getRequestedExtensionSidebarPresentation,
  holdFloatingExtensionSidebar,
  isExtensionSidebarFloatingOverridden,
  isFloatingExtensionSidebarHeld,
  notifyExtensionSidebarClosed,
  releaseFloatingExtensionSidebarHolds,
  resolveExtensionSidebarDockSide,
  setFloatingExtensionSidebarHeightOptions,
  setOpenExtensionSidebarPlacementSource,
  subscribeToExtensionSidebarPresentation,
} from './extensionSidebarLayout';
import {
  reduce,
  selectByLocation,
  type SlotAction,
  type SlotEnv,
  type SlotList,
  type SlotView,
} from './extensionSidebarSlots';
import { EXTENSION_SIDEBAR_DOCKED_LOCAL_STORAGE_KEY, getComponentMetaFromComponentId } from './extensionSidebarUtils';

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

export type ExtensionSidebarContextType = {
  /**
   * Whether the extension sidebar is open.
   */
  isOpen: boolean;
  /**
   * The id of the component that is currently docked in the sidebar. If the id is undefined, nothing will be rendered.
   */
  dockedComponentId: string | undefined;
  /**
   * Sest the id of the component that will be rendered in the extension sidebar.
   */
  setDockedComponentId: (componentId: string | undefined) => void;
  /**
   * The open sidebars by where they show.
   */
  slots: SlotView;
  /**
   * Whether the sidebar for this component is open, hidden or not.
   */
  isComponentOpen: (componentId: string) => boolean;
  /**
   * Opens the component's sidebar, where its plugin's layout puts it.
   */
  openComponent: (componentId: string, props?: Record<string, unknown>) => void;
  /**
   * Closes the component's sidebar, if it is open.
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
   * The heights the floating sidebar's extension lets core resize it between, or `null` while it lets core resize
   * none: core then shows no top or corner handle.
   */
  floatingHeightOptions: FloatingExtensionSidebarHeightOptions | null;
  /**
   * The floating sidebar's height once the user resized it, within `floatingHeightOptions` and the window; `undefined`
   * before, or while the extension lets core resize none, and the extension's own height applies.
   */
  floatingExtensionSidebarHeight: number | undefined;
  /** Set the floating sidebar's height; `undefined` goes back to the extension's own. */
  setFloatingExtensionSidebarHeight: (height: number | undefined) => void;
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
  dockedComponentId: undefined,
  setDockedComponentId: () => {},
  slots: { floating: [] },
  isComponentOpen: () => false,
  openComponent: () => {},
  closeComponent: () => {},
  availableComponents: new Map(),
  extensionSidebarWidth: DEFAULT_EXTENSION_SIDEBAR_WIDTH,
  setExtensionSidebarWidth: () => {},
  extensionSidebarHeight: DEFAULT_EXTENSION_SIDEBAR_HEIGHT,
  setExtensionSidebarHeight: () => {},
  floatingExtensionSidebarWidth: DEFAULT_FLOATING_EXTENSION_SIDEBAR_WIDTH,
  setFloatingExtensionSidebarWidth: () => {},
  floatingHeightOptions: null,
  floatingExtensionSidebarHeight: undefined,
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

/** What decides where a sidebar may show: the flags as the provider last rendered them, the picks as they are. */
const readPicks: SlotEnv['picks'] = (pluginId) => ({
  presentation: getRequestedExtensionSidebarPresentation(pluginId),
  dockSide: getRequestedExtensionSidebarDockSide(pluginId),
});

export const ExtensionSidebarContextProvider = ({ children }: ExtensionSidebarContextProps) => {
  // Turning the flag off docks a sidebar the user floated; the override (Composer) floats it regardless.
  const canFloat = useFlagGrafanaExtensionSidebarFloating();
  // The left and bottom docks need their own flag on top of floating's.
  const canPlace = useFlagGrafanaExtensionSidebarPlacements() && canFloat;
  const flags = useRef({ canFloat, canPlace });
  useLayoutEffect(() => {
    flags.current = { canFloat, canPlace };
  });
  const readEnv = useCallback(
    (): SlotEnv => ({ ...flags.current, override: isExtensionSidebarFloatingOverridden(), picks: readPicks }),
    []
  );
  const requestedDockSide = useSyncExternalStore(
    subscribeToExtensionSidebarPresentation,
    getRequestedExtensionSidebarDockSide
  );
  const floatingHeld = useSyncExternalStore(subscribeToExtensionSidebarPresentation, isFloatingExtensionSidebarHeld);
  const storedDockedPluginId = store.get(EXTENSION_SIDEBAR_DOCKED_LOCAL_STORAGE_KEY);
  const [extensionSidebarWidth, setExtensionSidebarWidth] = useLocalStorage(
    EXTENSION_SIDEBAR_WIDTH_LOCAL_STORAGE_KEY,
    DEFAULT_EXTENSION_SIDEBAR_WIDTH
  );
  const [floatingExtensionSidebarWidth, setFloatingExtensionSidebarWidth] = useLocalStorage(
    FLOATING_EXTENSION_SIDEBAR_WIDTH_LOCAL_STORAGE_KEY,
    DEFAULT_FLOATING_EXTENSION_SIDEBAR_WIDTH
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

  // The open sidebars and the slot each holds. Every change to them is an action, applied to the state as it is.
  const [slots, setSlots] = useState<SlotList>(() => {
    const dockedMeta = storedDockedPluginId ? getComponentMetaFromComponentId(storedDockedPluginId) : undefined;
    const componentIds = storedDockedPluginId && dockedMeta ? [storedDockedPluginId] : [];
    return reduce(
      [],
      { type: 'restore', componentIds },
      { canFloat, canPlace, override: isExtensionSidebarFloatingOverridden(), picks: readPicks }
    );
  });
  // Read before React renders again, so whatever acts right after an action sees where the sidebars are now.
  const latest = useRef(slots);
  const dispatch = useCallback(
    (action: SlotAction) => {
      const next = reduce(latest.current, action, readEnv());
      if (next !== latest.current) {
        latest.current = next;
        setSlots(next);
      }
    },
    [readEnv]
  );

  // The occupant: the only open sidebar, with the slot it holds.
  const occupant = slots.at(-1);
  const dockedComponentId = occupant?.componentId;
  const props = occupant?.props;
  const slotView = useMemo(() => selectByLocation(slots), [slots]);
  const dockedPluginId = getComponentMetaFromComponentId(dockedComponentId ?? '')?.pluginId;
  const presentation: ExtensionSidebarPresentation = occupant?.slot === 'floating' ? 'floating' : 'docked';
  const floatingHidden = presentation === 'floating' && floatingHeld;

  // A sidebar moves when the user, its plugin or the Composer override changes its layout, and when a flag changes.
  const overridden = useRef(isExtensionSidebarFloatingOverridden());
  useLayoutEffect(
    () =>
      subscribeToExtensionSidebarPresentation((move) => {
        const override = isExtensionSidebarFloatingOverridden();
        if (override !== overridden.current) {
          overridden.current = override;
          dispatch({ type: 'override', on: override });
        }
        if (move) {
          dispatch({ type: 'move', pluginId: move.pluginId, to: move.to });
        }
      }),
    [dispatch]
  );
  useLayoutEffect(() => {
    setOpenExtensionSidebarPlacementSource(
      (pluginId) =>
        latest.current.find((entry) => getComponentMetaFromComponentId(entry.componentId)?.pluginId === pluginId)?.slot
    );
    return () => setOpenExtensionSidebarPlacementSource(undefined);
  }, []);
  const flagsSeen = useRef({ canFloat, canPlace });
  useEffect(() => {
    if (flagsSeen.current.canFloat !== canFloat || flagsSeen.current.canPlace !== canPlace) {
      flagsSeen.current = { canFloat, canPlace };
      dispatch({ type: 'env' });
    }
  }, [canFloat, canPlace, dispatch]);

  useEffect(() => {
    if (isLoading) {
      return;
    }
    // A component its plugin no longer offers, or that names none, closes.
    dispatch({
      type: 'offered',
      isOffered: (componentId) => {
        const meta = getComponentMetaFromComponentId(componentId);
        const plugin = meta ? availableComponents.get(meta.pluginId) : undefined;
        return !!meta && !!plugin?.addedComponents.some((c) => c.title === meta.componentTitle);
      },
    });
  }, [isLoading, availableComponents, dockedComponentId, dispatch]);

  const setDockedComponentWithProps = useCallback(
    (componentId: string | undefined, props?: Record<string, unknown>) => {
      if (componentId === undefined) {
        dispatch({ type: 'close' });
        return;
      }
      // Any request to open it shows a floating sidebar a page holds hidden.
      releaseFloatingExtensionSidebarHolds();
      dispatch({ type: 'open', componentId, props });
    },
    [dispatch]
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
        setDockedComponentWithProps(
          JSON.stringify({ pluginId: event.payload.pluginId, componentTitle: event.payload.componentTitle }),
          event.payload.props
        );
      }
    };

    const closeSidebarHandler = () => {
      dispatch({ type: 'close' });
    };

    const toggleSidebarHandler = (event: ToggleExtensionSidebarEvent) => {
      const currentComponentMeta = getComponentMetaFromComponentId(dockedComponentId ?? '');
      const isCurrentlyOpen =
        currentComponentMeta?.pluginId === event.payload.pluginId &&
        currentComponentMeta?.componentTitle === event.payload.componentTitle;

      // Open but held hidden, it reads as closed, so a toggle shows it.
      if (isCurrentlyOpen && !floatingHidden) {
        closeSidebarHandler();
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
  }, [setDockedComponentWithProps, dispatch, availableComponents, dockedComponentId, floatingHidden]);

  // Closing the sidebar, or replacing its component, ends what lived in it (a Composer session).
  const shownComponentId = useRef(dockedComponentId);
  useEffect(() => {
    const previous = shownComponentId.current;
    shownComponentId.current = dockedComponentId;
    if (previous !== undefined && previous !== dockedComponentId) {
      notifyExtensionSidebarClosed();
    }
  }, [dockedComponentId]);
  // The sizes were the shown extension's. A layout cleanup runs before the next extension's effects, where it declares
  // its own; the close notice above runs after them, so clearing there would drop that declaration.
  useLayoutEffect(() => () => setFloatingExtensionSidebarHeightOptions(null), [dockedComponentId]);

  // update the stored docked component id when it changes
  useEffect(() => {
    // wait for the plugin links to be loaded before we update the stored docked component id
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
      const placement = getExtensionSidebarPlacement(pluginId);
      reportInteraction('grafana_extension_sidebar_changed', {
        opened: opened,
        componentTitle: (opened ? componentMeta : storedComponentMeta)?.componentTitle,
        pluginId,
        fromLocalstorage: storedComponentId === dockedComponentId,
        // Read here rather than from state, so a layout switch alone does not report an open or close.
        presentation: placement === 'floating' ? 'floating' : 'docked',
        // Where it opened or closed: `presentation` alone does not say which edge a docked sidebar was on.
        placement,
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
        isOpen: dockedComponentId !== undefined,
        dockedComponentId,
        setDockedComponentId: (componentId) => setDockedComponentWithProps(componentId, undefined),
        slots: slotView,
        isComponentOpen: (componentId) => slots.some((entry) => entry.componentId === componentId),
        openComponent: setDockedComponentWithProps,
        closeComponent: (componentId) => dispatch({ type: 'close', componentId }),
        availableComponents,
        extensionSidebarWidth: Math.min(
          Math.max(extensionSidebarWidth ?? DEFAULT_EXTENSION_SIDEBAR_WIDTH, MIN_EXTENSION_SIDEBAR_WIDTH),
          MAX_EXTENSION_SIDEBAR_WIDTH
        ),
        setExtensionSidebarWidth,
        extensionSidebarHeight: Math.min(
          Math.max(extensionSidebarHeight ?? DEFAULT_EXTENSION_SIDEBAR_HEIGHT, MIN_EXTENSION_SIDEBAR_HEIGHT),
          getMaxExtensionSidebarHeight(windowHeight)
        ),
        setExtensionSidebarHeight,
        floatingExtensionSidebarWidth: Math.min(
          Math.max(
            floatingExtensionSidebarWidth ?? DEFAULT_FLOATING_EXTENSION_SIDEBAR_WIDTH,
            MIN_FLOATING_EXTENSION_SIDEBAR_WIDTH
          ),
          MAX_FLOATING_EXTENSION_SIDEBAR_WIDTH
        ),
        setFloatingExtensionSidebarWidth,
        floatingHeightOptions,
        floatingExtensionSidebarHeight:
          floatingHeightOptions && typeof storedFloatingHeight === 'number'
            ? Math.min(
                Math.max(storedFloatingHeight, floatingHeightOptions.minHeight),
                getMaxFloatingExtensionSidebarHeight(windowHeight)
              )
            : undefined,
        setFloatingExtensionSidebarHeight: (height) =>
          height === undefined ? removeStoredFloatingHeight() : setStoredFloatingHeight(height),
        presentation,
        // A floating sidebar docks on the side its plugin picked, once it docks.
        dockSide:
          occupant && occupant.slot !== 'floating'
            ? occupant.slot
            : resolveExtensionSidebarDockSide(requestedDockSide, canPlace, dockedPluginId),
        floatingHidden,
        props,
      }}
    >
      {children}
    </ExtensionSidebarContext.Provider>
  );
};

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
