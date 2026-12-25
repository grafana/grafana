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
import {
  ASSISTANT_APP_ID,
  ASSISTANT_ONBOARDING_APP_ID,
  DOCS_PLUGIN_APP_ID,
  PATHFINDER_APP_ID,
} from 'app/core/appPluginIds';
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
  getExtensionSidebarPlacement,
  getFloatingExtensionSidebarHeightOptions,
  getRequestedExtensionSidebarDockSide,
  getRequestedExtensionSidebarPresentation,
  isExtensionSidebarFloatingOverridden,
  notifyExtensionSidebarClosed,
  resolveExtensionSidebarDockSide,
  resolveExtensionSidebarPresentation,
  setFloatingExtensionSidebarHeightOptions,
  subscribeToExtensionSidebarPresentation,
} from './extensionSidebarLayout';
import { EXTENSION_SIDEBAR_DOCKED_LOCAL_STORAGE_KEY, getComponentMetaFromComponentId } from './extensionSidebarUtils';

const EXTENSION_SIDEBAR_WIDTH_LOCAL_STORAGE_KEY = 'grafana.navigation.extensionSidebarWidth';
const EXTENSION_SIDEBAR_HEIGHT_LOCAL_STORAGE_KEY = 'grafana.navigation.extensionSidebarHeight';
const FLOATING_EXTENSION_SIDEBAR_WIDTH_LOCAL_STORAGE_KEY = 'grafana.navigation.extensionSidebarFloatingWidth';
const FLOATING_EXTENSION_SIDEBAR_HEIGHT_LOCAL_STORAGE_KEY = 'grafana.navigation.extensionSidebarFloatingHeight';
const PERMITTED_EXTENSION_SIDEBAR_PLUGINS = [
  ASSISTANT_APP_ID,
  ASSISTANT_ONBOARDING_APP_ID,
  'grafana-dash-app',
  // The docs plugin ID is transitioning from grafana-grafanadocsplugin-app to grafana-pathfinder-app.
  // Support both until that migration is complete.
  DOCS_PLUGIN_APP_ID,
  PATHFINDER_APP_ID,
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

  props?: Record<string, unknown>;
};

const ExtensionSidebarContext = createContext<ExtensionSidebarContextType>({
  isOpen: false,
  dockedComponentId: undefined,
  setDockedComponentId: () => {},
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
});

export function useExtensionSidebarContext() {
  return useContext(ExtensionSidebarContext);
}

interface ExtensionSidebarContextProps {
  children: ReactNode;
}

/**
 * The element focused when the sidebar opened, with the attributes needed to find it again if it unmounts.
 * Opening from a menu can focus a menu item that unmounts when the menu closes, and a menu trigger can be
 * replaced when the sidebar opens, so the element itself may be gone by the time the sidebar closes.
 */
interface PreviousFocus {
  element: HTMLElement;
  /** CSS selector matching the element, or for a menu trigger its replacement after the sidebar closes. */
  selector: string | undefined;
  /** Position of the element among the elements matching `selector`. Undefined if it was not among them. */
  index: number | undefined;
  /** How many elements matched `selector` when the sidebar opened, to notice if the set changed. */
  matchCount: number;
}

const MENU_ITEM_SELECTOR = '[role="menuitem"], [role="menuitemradio"], [role="menuitemcheckbox"]';

function rememberPreviousFocus(): PreviousFocus | null {
  const active = document.activeElement instanceof HTMLElement ? document.activeElement : null;
  if (!active) {
    return null;
  }

  let element = active;
  let selector: string | undefined;
  if (active.closest(MENU_ITEM_SELECTOR)) {
    // Opened from a menu: return focus to the menu's trigger instead of the item, which unmounts with the menu.
    const menu = active.closest('[role="menu"]');
    const controlsSelector = menu?.id ? `[aria-controls="${CSS.escape(menu.id)}"]` : undefined;
    const trigger = controlsSelector ? document.querySelector<HTMLElement>(controlsSelector) : null;
    if (trigger && controlsSelector) {
      element = trigger;
      selector = controlsSelector;
    } else {
      // The extension toolbar menu trigger is replaced by the open plugin's button while the sidebar is open,
      // and a new trigger with the same test id renders once it closes. The Assistant Chat button shares the test
      // id, but points at its own menu with `aria-controls` while that menu is open, so leave it out.
      const triggers = document.querySelectorAll<HTMLElement>(
        '[data-testid="extension-toolbar-button-open"][aria-expanded="true"]:not([aria-controls])'
      );
      if (triggers.length === 1) {
        element = triggers[0];
        const label = element.getAttribute('aria-label');
        selector = label
          ? `[data-testid="extension-toolbar-button-open"][aria-label="${CSS.escape(label)}"]`
          : '[data-testid="extension-toolbar-button-open"]';
      }
    }
  }

  if (!selector) {
    const testId = element.getAttribute('data-testid');
    const label = element.getAttribute('aria-label');
    if (testId) {
      selector = `[data-testid="${CSS.escape(testId)}"]`;
    } else if (label) {
      selector = `${element.tagName.toLowerCase()}[aria-label="${CSS.escape(label)}"]`;
    }
  }

  const matches = selector ? Array.from(document.querySelectorAll(selector)) : [];
  const index = matches.indexOf(element);
  return { element, selector, index: index >= 0 ? index : undefined, matchCount: matches.length };
}

function resolvePreviousFocus({ element, selector, index, matchCount }: PreviousFocus): HTMLElement | null {
  if (element.isConnected) {
    return element;
  }
  if (!selector || index === undefined) {
    return null;
  }
  const matches = document.querySelectorAll<HTMLElement>(selector);
  // Only trust the saved position if the same number of elements still match, so focus does not land elsewhere.
  return matches.length === matchCount ? (matches[index] ?? null) : null;
}

export const ExtensionSidebarContextProvider = ({ children }: ExtensionSidebarContextProps) => {
  const [props, setProps] = useState<Record<string, unknown> | undefined>(undefined);
  const requestedPresentation = useSyncExternalStore(
    subscribeToExtensionSidebarPresentation,
    getRequestedExtensionSidebarPresentation
  );
  const floatingOverridden = useSyncExternalStore(
    subscribeToExtensionSidebarPresentation,
    isExtensionSidebarFloatingOverridden
  );
  // Turning the flag off docks a sidebar the user floated; the override (Composer) floats it regardless.
  const canFloat = useFlagGrafanaExtensionSidebarFloating();
  // The left and bottom docks need their own flag on top of floating's.
  const canPlace = useFlagGrafanaExtensionSidebarPlacements() && canFloat;
  const requestedDockSide = useSyncExternalStore(
    subscribeToExtensionSidebarPresentation,
    getRequestedExtensionSidebarDockSide
  );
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

  // check if the stored docked component is still available
  let defaultDockedComponentId: string | undefined;
  if (storedDockedPluginId) {
    const dockedMeta = getComponentMetaFromComponentId(storedDockedPluginId);
    if (dockedMeta) {
      defaultDockedComponentId = storedDockedPluginId;
    }
  }
  const [dockedComponentId, setDockedComponentId] = useState<string | undefined>(defaultDockedComponentId);
  const dockedPluginId = getComponentMetaFromComponentId(dockedComponentId ?? '')?.pluginId;
  const presentation: ExtensionSidebarPresentation = resolveExtensionSidebarPresentation(
    requestedPresentation,
    canFloat,
    dockedPluginId,
    floatingOverridden
  );

  useEffect(() => {
    if (isLoading) {
      return;
    }

    if (dockedComponentId) {
      const dockedMeta = getComponentMetaFromComponentId(dockedComponentId);
      if (dockedMeta) {
        const plugin = availableComponents.get(dockedMeta.pluginId);
        if (!plugin || !plugin.addedComponents.some((c) => c.title === dockedMeta.componentTitle)) {
          setDockedComponentId(undefined);
        }
      } else {
        // no component found, so we clear the docked component id
        setDockedComponentId(undefined);
      }
    }
  }, [isLoading, availableComponents, dockedComponentId]);

  const previousFocusRef = useRef<PreviousFocus | null>(null);
  const setDockedComponentWithProps = useCallback(
    (componentId: string | undefined, props?: Record<string, unknown>) => {
      if (componentId !== undefined && dockedComponentId === undefined) {
        previousFocusRef.current = rememberPreviousFocus();
      }
      setProps(props);
      setDockedComponentId(componentId);
    },
    [dockedComponentId, setDockedComponentId]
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
      setDockedComponentId(undefined);
    };

    const toggleSidebarHandler = (event: ToggleExtensionSidebarEvent) => {
      const currentComponentMeta = getComponentMetaFromComponentId(dockedComponentId ?? '');
      const isCurrentlyOpen =
        currentComponentMeta?.pluginId === event.payload.pluginId &&
        currentComponentMeta?.componentTitle === event.payload.componentTitle;

      if (isCurrentlyOpen) {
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
  }, [setDockedComponentWithProps, availableComponents, dockedComponentId]);

  // Closing the sidebar, or replacing its component, ends what lived in it (a Composer session).
  const shownComponentId = useRef(dockedComponentId);
  useEffect(() => {
    const previous = shownComponentId.current;
    shownComponentId.current = dockedComponentId;
    if (previous !== undefined && previous !== dockedComponentId) {
      notifyExtensionSidebarClosed();
      if (dockedComponentId === undefined) {
        const previousFocus = previousFocusRef.current;
        previousFocusRef.current = null;
        if (previousFocus) {
          requestAnimationFrame(() => {
            const target = resolvePreviousFocus(previousFocus);
            if (target?.isConnected && (!document.activeElement || document.activeElement === document.body)) {
              target.focus();
            }
          });
        }
      }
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
      reportInteraction('grafana_extension_sidebar_changed', {
        opened: opened,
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
        isOpen: dockedComponentId !== undefined,
        dockedComponentId,
        setDockedComponentId: (componentId) => setDockedComponentWithProps(componentId, undefined),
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
        dockSide: resolveExtensionSidebarDockSide(requestedDockSide, canPlace, dockedPluginId),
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
  if (availableComponents.has(PATHFINDER_APP_ID)) {
    return PATHFINDER_APP_ID;
  }

  if (availableComponents.has(DOCS_PLUGIN_APP_ID)) {
    return DOCS_PLUGIN_APP_ID;
  }

  return undefined;
}
