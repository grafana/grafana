import { store } from '@grafana/data';
import { reportInteraction } from '@grafana/runtime';
import { FlagKeys, getFeatureFlagClient } from '@grafana/runtime/internal';

/**
 * How the open extension sidebar is laid out: `docked` as a column next to the page, or `floating` over the
 * page at its bottom centre. The same container and extension instance render in both, so switching
 * never remounts the extension.
 */
export type ExtensionSidebarPresentation = 'docked' | 'floating';

/** The sidebar floats until the user picks a layout; the pick then holds on every page. */
const DEFAULT_PRESENTATION: ExtensionSidebarPresentation = 'floating';

const PRESENTATION_LOCAL_STORAGE_KEY = 'grafana.navigation.extensionSidebarPresentation';
/**
 * Where the layout was remembered per kind of page (dashboards and notebooks, everything else). Read once, so a
 * user who floated it on either kind keeps floating; removed with the first pick.
 */
const LEGACY_PRESENTATION_LOCAL_STORAGE_KEY = 'grafana.navigation.extensionSidebarPresentationBySurface';

/**
 * Plugins that draw their own floating surface and drag handle, and can dock again through the restricted
 * `extensionSidebar` API. Any other sidebar plugin always docks.
 */
const FLOATING_EXTENSION_SIDEBAR_PLUGINS = ['grafana-assistant-app'];

/**
 * The plugin the layout functions act for when they are not given one: the Assistant, whose layout and side the
 * storage keys below have always held.
 */
const DEFAULT_LAYOUT_PLUGIN = FLOATING_EXTENSION_SIDEBAR_PLUGINS[0];

function supportsFloating(pluginId: string | undefined): pluginId is string {
  return pluginId !== undefined && FLOATING_EXTENSION_SIDEBAR_PLUGINS.includes(pluginId);
}

/**
 * Two inputs decide the layout:
 * - the layout the user asked for, the same on every page, through the restricted `extensionSidebar` API.
 *   Floating only applies while `grafana.extensionSidebarFloating` is on.
 * - an override that floats the sidebar for a while whatever the user asked for, such as a Composer session.
 *   It does not need the flag. Turning it off brings the user's layout back.
 * Either way, only a plugin that supports floating floats. `ExtensionSidebarContextProvider` resolves the
 * effective layout.
 *
 * Module state on purpose: there is one extension sidebar per page, and plugins reach it only through the
 * restricted API, not an app event any plugin could publish. The requested layout is loaded lazily from local
 * storage; the override is never persisted, since whatever turned it on is gone after a reload.
 *
 * What a plugin asked for is where its sidebar opens next, kept per plugin. The Assistant's is the only one that
 * is stored, under the keys below, because it is the only plugin that can float or pick a side.
 */
interface LayoutPick {
  presentation?: ExtensionSidebarPresentation;
  dockSide?: ExtensionSidebarDockSide;
}

const picks = new Map<string, LayoutPick>();
let floatingOverride = false;

/** A sidebar the user or its plugin moved, and the placement its picks now put it in. */
export interface ExtensionSidebarMove {
  pluginId: string;
  to: ExtensionSidebarPlacement;
}

type LayoutListener = (move?: ExtensionSidebarMove) => void;

const listeners = new Set<LayoutListener>();
const closeListeners = new Set<() => void>();

/**
 * Tells every listener the layout changed. `movedPluginId` names the plugin whose layout or side changed, and the
 * listeners hear where its picks now put its sidebar.
 */
function notify(movedPluginId?: string) {
  if (listeners.size === 0) {
    return;
  }
  const move =
    movedPluginId === undefined
      ? undefined
      : { pluginId: movedPluginId, to: getPickedExtensionSidebarPlacement(movedPluginId) };
  listeners.forEach((listener) => listener(move));
}

function pickOf(pluginId: string): LayoutPick {
  let pick = picks.get(pluginId);
  if (!pick) {
    pick = {};
    picks.set(pluginId, pick);
  }
  return pick;
}

function isPresentation(value: unknown): value is ExtensionSidebarPresentation {
  return value === 'docked' || value === 'floating';
}

function loadRequested(): ExtensionSidebarPresentation {
  const stored = store.get(PRESENTATION_LOCAL_STORAGE_KEY);
  if (isPresentation(stored)) {
    return stored;
  }
  const legacy: unknown = store.getObject(LEGACY_PRESENTATION_LOCAL_STORAGE_KEY, {});
  const legacyPicks = legacy && typeof legacy === 'object' ? Object.values(legacy).filter(isPresentation) : [];
  // Floated on either kind of page: keep floating. Docked on every kind the user picked for: stay docked.
  if (legacyPicks.length > 0 && legacyPicks.every((pick) => pick === 'docked')) {
    return 'docked';
  }
  return DEFAULT_PRESENTATION;
}

/** Whether the user may float the extension sidebar. The override floats it regardless. */
export function canFloatExtensionSidebar(): boolean {
  return getFeatureFlagClient().getBooleanValue(FlagKeys.GrafanaExtensionSidebarFloating, false);
}

/**
 * Whether the user may dock the sidebar on the left or at the bottom, move it from the Chat button's menu, and pop
 * it up: `grafana.extensionSidebarPlacements`, on top of floating's flag, which the other edges need.
 */
export function canPlaceExtensionSidebar(): boolean {
  return (
    canFloatExtensionSidebar() &&
    getFeatureFlagClient().getBooleanValue(FlagKeys.GrafanaExtensionSidebarPlacements, false)
  );
}

/**
 * Sets the layout `pluginId`'s sidebar opens in next, for every page; without a plugin, the Assistant's. Floating is
 * ignored while `canFloatExtensionSidebar()` is false, and a plugin that cannot float has no layout to set.
 * Docking also turns the override off: the user's choice wins, and whatever turned it on carries on docked.
 */
export function setExtensionSidebarPresentation(
  presentation: ExtensionSidebarPresentation,
  pluginId: string = DEFAULT_LAYOUT_PLUGIN
): void {
  if (!supportsFloating(pluginId) || (presentation === 'floating' && !canFloatExtensionSidebar())) {
    return;
  }
  const endsOverride = presentation === 'docked' && floatingOverride;
  const from = getRequestedExtensionSidebarPresentation(pluginId);
  if (presentation === from && !endsOverride) {
    return;
  }
  if (endsOverride) {
    floatingOverride = false;
  }
  if (presentation !== from) {
    pickOf(pluginId).presentation = presentation;
    store.set(PRESENTATION_LOCAL_STORAGE_KEY, presentation);
    store.delete(LEGACY_PRESENTATION_LOCAL_STORAGE_KEY);
    reportInteraction('grafana_extension_sidebar_presentation_changed', { from, to: presentation });
  }
  notify(pluginId);
}

/**
 * Floats the sidebar while on, until it is turned off or the user docks it. Turning it off brings back the
 * layout the user asked for: the one from before, or the last one they chose since.
 */
export function setExtensionSidebarFloatingOverride(on: boolean): void {
  if (floatingOverride !== on) {
    floatingOverride = on;
    notify();
  }
}

/** Whether the override floats the sidebar right now. Subscribe with `subscribeToExtensionSidebarPresentation`. */
export function isExtensionSidebarFloatingOverridden(): boolean {
  return floatingOverride;
}

/**
 * The layout `pluginId`'s sidebar shows on the current page, given the requested one: floating only for a plugin
 * that supports it, and then while the override is on or while the flag allows the requested floating.
 */
export function resolveExtensionSidebarPresentation(
  requestedPresentation: ExtensionSidebarPresentation,
  canFloat: boolean,
  pluginId: string | undefined,
  floatingOverridden = false
): ExtensionSidebarPresentation {
  return supportsFloating(pluginId) && (floatingOverridden || (canFloat && requestedPresentation === 'floating'))
    ? 'floating'
    : 'docked';
}

/** The layout `pluginId`'s sidebar shows on the current page. */
export function getEffectiveExtensionSidebarPresentation(pluginId: string | undefined): ExtensionSidebarPresentation {
  return resolveExtensionSidebarPresentation(
    getRequestedExtensionSidebarPresentation(pluginId),
    canFloatExtensionSidebar(),
    pluginId,
    isExtensionSidebarFloatingOverridden()
  );
}

/**
 * The layout `pluginId`'s sidebar opens in next, before the feature flag and the override apply; without a plugin,
 * the Assistant's. A plugin that cannot float always docks.
 */
export function getRequestedExtensionSidebarPresentation(
  pluginId: string | undefined = DEFAULT_LAYOUT_PLUGIN
): ExtensionSidebarPresentation {
  if (!supportsFloating(pluginId)) {
    return 'docked';
  }
  const pick = pickOf(pluginId);
  pick.presentation ??= loadRequested();
  return pick.presentation;
}

/**
 * Which edge of the page content the docked sidebar sits on. `left` puts it between the nav and the page, and
 * `bottom` below the page, past the nav. Both need `canPlaceExtensionSidebar()`.
 */
export type ExtensionSidebarDockSide = 'left' | 'right' | 'bottom';

const DOCK_SIDE_LOCAL_STORAGE_KEY = 'grafana.navigation.extensionSidebarDockSide';

function loadRequestedDockSide(): ExtensionSidebarDockSide {
  try {
    const stored = store.get(DOCK_SIDE_LOCAL_STORAGE_KEY);
    return stored === 'left' || stored === 'bottom' ? stored : 'right';
  } catch {
    // Blocked storage throws on access; dock where the sidebar always docked.
    return 'right';
  }
}

/**
 * The side the user last docked `pluginId`'s sidebar on, which is where it docks next, before the feature flag
 * applies; without a plugin, the Assistant's. A plugin that cannot float always docks on the right.
 */
export function getRequestedExtensionSidebarDockSide(
  pluginId: string | undefined = DEFAULT_LAYOUT_PLUGIN
): ExtensionSidebarDockSide {
  if (!supportsFloating(pluginId)) {
    return 'right';
  }
  const pick = pickOf(pluginId);
  pick.dockSide ??= loadRequestedDockSide();
  return pick.dockSide;
}

/**
 * The side `pluginId`'s docked sidebar shows on: the requested one while placements are allowed, for a plugin that
 * supports floating; else the right. Any other plugin has no drag handle to move it back with.
 */
export function resolveExtensionSidebarDockSide(
  requestedSide: ExtensionSidebarDockSide,
  canPlace: boolean,
  pluginId: string | undefined
): ExtensionSidebarDockSide {
  return canPlace && supportsFloating(pluginId) ? requestedSide : 'right';
}

/**
 * Sets the side `pluginId`'s sidebar docks on, for every page; the next dock, by drag or by the extension, uses it.
 * Without a plugin, the Assistant's. A plugin that cannot float has no side to set.
 */
export function setExtensionSidebarDockSide(
  side: ExtensionSidebarDockSide,
  pluginId: string = DEFAULT_LAYOUT_PLUGIN
): void {
  if (!supportsFloating(pluginId)) {
    return;
  }
  const from = getRequestedExtensionSidebarDockSide(pluginId);
  if (side === from) {
    return;
  }
  pickOf(pluginId).dockSide = side;
  try {
    store.set(DOCK_SIDE_LOCAL_STORAGE_KEY, side);
  } catch {
    // Kept for this page load only.
  }
  reportInteraction('grafana_extension_sidebar_dock_side_changed', { from, to: side });
  notify(pluginId);
}

/** Where the open sidebar shows: docked on an edge of the page, or floating over it. */
export type ExtensionSidebarPlacement = ExtensionSidebarDockSide | 'floating';

/**
 * Where the open sidebars show, which the provider registers: the slot an open sidebar holds is the only truth for
 * where it is. `undefined` for a plugin whose sidebar is not open.
 */
let openPlacementSource: ((pluginId: string | undefined) => ExtensionSidebarPlacement | undefined) | undefined;

/** @internal Registered by `ExtensionSidebarContextProvider`; `undefined` unregisters it. */
export function setOpenExtensionSidebarPlacementSource(source: typeof openPlacementSource): void {
  openPlacementSource = source;
}

/**
 * Where `pluginId`'s sidebar shows while it is open, and where it opens while it is closed. The one place the
 * presentation and the dock side combine, for core's own controls and the extension's alike.
 */
export function getExtensionSidebarPlacement(pluginId: string | undefined): ExtensionSidebarPlacement {
  return openPlacementSource?.(pluginId) ?? getResolvedExtensionSidebarPlacement(pluginId);
}

/** Where the picks, the flags and the override put `pluginId`'s sidebar, whether it is open or not. */
function getResolvedExtensionSidebarPlacement(pluginId: string | undefined): ExtensionSidebarPlacement {
  if (getEffectiveExtensionSidebarPresentation(pluginId) === 'floating') {
    return 'floating';
  }
  return resolveExtensionSidebarDockSide(
    getRequestedExtensionSidebarDockSide(pluginId),
    canPlaceExtensionSidebar(),
    pluginId
  );
}

/**
 * Where `pluginId`'s picks put its sidebar, before the override floats it: where it opens next, and where it goes
 * back to when the override ends.
 */
export function getPickedExtensionSidebarPlacement(pluginId: string | undefined): ExtensionSidebarPlacement {
  const presentation = resolveExtensionSidebarPresentation(
    getRequestedExtensionSidebarPresentation(pluginId),
    canFloatExtensionSidebar(),
    pluginId
  );
  return presentation === 'floating'
    ? 'floating'
    : resolveExtensionSidebarDockSide(
        getRequestedExtensionSidebarDockSide(pluginId),
        canPlaceExtensionSidebar(),
        pluginId
      );
}

/**
 * Where the sidebar of an extension that supports floating shows: what the restricted API reports, since only such
 * an extension has controls that move it. Any other always docks on the right.
 */
export function getFloatingExtensionSidebarPlacement(): ExtensionSidebarPlacement {
  return getExtensionSidebarPlacement(DEFAULT_LAYOUT_PLUGIN);
}

/**
 * What moved the sidebar: the Chat button's menu, one of its keyboard shortcuts, the extension through the restricted
 * API, or a drag of the sidebar itself.
 */
export type ExtensionSidebarPlacementSource = 'chat_menu' | 'shortcut' | 'plugin' | 'drag';

/**
 * Moves `pluginId`'s sidebar, for every page: floating over the page, or docked on that edge. Without a plugin, the
 * Assistant's. Reports the move once, with what made it, when the sidebar ends up somewhere else.
 */
export function setExtensionSidebarPlacement(
  placement: ExtensionSidebarPlacement,
  source: ExtensionSidebarPlacementSource,
  pluginId: string = DEFAULT_LAYOUT_PLUGIN
): void {
  const previous = getResolvedExtensionSidebarPlacement(pluginId);
  if (placement === 'floating') {
    setExtensionSidebarPresentation('floating', pluginId);
  } else {
    // The side first, so the sidebar never shows docked on the other one.
    setExtensionSidebarDockSide(placement, pluginId);
    setExtensionSidebarPresentation('docked', pluginId);
  }
  const next = getResolvedExtensionSidebarPlacement(pluginId);
  if (next !== previous) {
    reportInteraction('grafana_extension_sidebar_placement_changed', {
      placement: next,
      previous_placement: previous,
      source,
    });
  }
}

/** For `useSyncExternalStore`. A change that moved a sidebar passes the move. */
export function subscribeToExtensionSidebarPresentation(listener: LayoutListener): () => void {
  listeners.add(listener);
  return () => {
    listeners.delete(listener);
  };
}

/**
 * Calls `listener` whenever the open extension sidebar closes, or its component is replaced by another one.
 * Returns an unsubscribe. For whatever lives only while the sidebar shows, such as a Composer session.
 */
export function onExtensionSidebarClosed(listener: () => void): () => void {
  closeListeners.add(listener);
  return () => {
    closeListeners.delete(listener);
  };
}

/** @internal Called by `ExtensionSidebarContextProvider` when the open sidebar closes. */
export function notifyExtensionSidebarClosed(): void {
  [...closeListeners].forEach((listener) => listener());
}

/**
 * Holds on the floating sidebar: while any is held, a floating sidebar stays mounted but hidden. A page that
 * offers its own Assistant prompt holds it until the prompt is submitted, so the page does not show two inputs
 * for the same thing. Any request to open the sidebar releases every hold, so the user opening it, or the page
 * handing its prompt over, shows it. Module state for the same reason as the layout: one sidebar per page.
 */
const floatingHolds = new Set<symbol>();

/** Holds the floating sidebar hidden; returns the release. */
export function holdFloatingExtensionSidebar(): () => void {
  const hold = Symbol('floating-extension-sidebar-hold');
  floatingHolds.add(hold);
  listeners.forEach((listener) => listener());
  return () => {
    if (floatingHolds.delete(hold)) {
      listeners.forEach((listener) => listener());
    }
  };
}

/** Releases every hold, when something asks to open the sidebar. */
export function releaseFloatingExtensionSidebarHolds(): void {
  if (floatingHolds.size > 0) {
    floatingHolds.clear();
    listeners.forEach((listener) => listener());
  }
}

/** Whether a floating sidebar is held hidden. Subscribe with `subscribeToExtensionSidebarPresentation`. */
export function isFloatingExtensionSidebarHeld(): boolean {
  return floatingHolds.size > 0;
}

/**
 * A request to collapse the floating sidebar: `drag` when the user dragged it to the bottom edge, `resize` when they
 * resized it down to the extension's collapsed height; and whether the pointer or the keyboard asked.
 */
export interface FloatingExtensionSidebarCollapseRequest {
  method: 'drag' | 'resize';
  input: 'pointer' | 'keyboard';
}

/** Who wants to hear that the user asked to collapse the floating sidebar. Module state for the same reason. */
const collapseListeners = new Set<(request: FloatingExtensionSidebarCollapseRequest) => void>();

/** Subscribes to requests to collapse the floating sidebar; returns the unsubscribe. */
export function subscribeToFloatingExtensionSidebarCollapse(
  listener: (request: FloatingExtensionSidebarCollapseRequest) => void
): () => void {
  collapseListeners.add(listener);
  return () => {
    collapseListeners.delete(listener);
  };
}

/** Whether anything listens for collapse requests; extensions listen only while there is something to collapse. */
export function canCollapseFloatingExtensionSidebar(): boolean {
  return collapseListeners.size > 0;
}

/** Asks the floating sidebar's extension to collapse. */
export function collapseFloatingExtensionSidebar(
  request: FloatingExtensionSidebarCollapseRequest = { method: 'drag', input: 'pointer' }
): void {
  collapseListeners.forEach((listener) => listener(request));
  reportInteraction('grafana_extension_sidebar_floating_collapsed', { method: request.method });
}

/** The floating heights the sidebar's extension declared with `setSizing`. */
export interface FloatingExtensionSidebarHeightOptions {
  minHeight: number;
  collapsedHeight?: number;
}

/**
 * The floating heights the extension declared, or `null` while it declares none: core then shows no top or corner
 * handle and leaves the height to the extension. Module state for the same reason as the layout.
 */
let floatingHeightOptions: FloatingExtensionSidebarHeightOptions | null = null;

/** Sets the floating heights the extension declared. A call that changes nothing notifies no one. */
export function setFloatingExtensionSidebarHeightOptions(options: FloatingExtensionSidebarHeightOptions | null): void {
  // The extension calls this whenever its surface resizes, which a resize itself does.
  if (
    options?.minHeight === floatingHeightOptions?.minHeight &&
    options?.collapsedHeight === floatingHeightOptions?.collapsedHeight
  ) {
    return;
  }
  floatingHeightOptions = options;
  notify();
}

/** The floating heights the extension declared. Subscribe with `subscribeToExtensionSidebarPresentation`. */
export function getFloatingExtensionSidebarHeightOptions(): FloatingExtensionSidebarHeightOptions | null {
  return floatingHeightOptions;
}

/**
 * Who opens the sidebar's extension in a window of its own when the user asks to. The extension listens for the
 * page's lifetime, while its browser can open such a window. Module state for the same reason as the layout.
 */
const popOutListeners = new Set<() => void>();

/** Subscribes to requests to open the sidebar's extension in a new window; returns the unsubscribe. */
export function subscribeToExtensionSidebarPopOut(listener: () => void): () => void {
  popOutListeners.add(listener);
  return () => {
    popOutListeners.delete(listener);
  };
}

/** Whether the sidebar's extension can open in a new window: something listens for the request. */
export function canPopOutExtensionSidebar(): boolean {
  return popOutListeners.size > 0;
}

/**
 * Asks the sidebar's extension to open in a new window. Call it from the user's click, before anything awaits:
 * the browser opens the window only during the click.
 */
export function popOutExtensionSidebar(): void {
  popOutListeners.forEach((listener) => listener());
}

/** Brings the sidebar back from its own window, while it shows in one. Module state for the same reason. */
let popIn: (() => void) | undefined;

/**
 * Marks the sidebar's extension as shown in a window of its own until the returned function is called. Core's
 * controls then mark it there, and call `onPopIn` first when the user moves it from them, to bring it back.
 */
export function trackExtensionSidebarPopOut(onPopIn: () => void): () => void {
  popIn = onPopIn;
  notify();
  return () => {
    if (popIn === onPopIn) {
      popIn = undefined;
      notify();
    }
  };
}

/** Whether the sidebar's extension shows in a window of its own. For `useSyncExternalStore`, with the layout's. */
export function isExtensionSidebarPoppedOut(): boolean {
  return popIn !== undefined;
}

/** Brings the sidebar's extension back from its own window, if it shows in one, before core moves it. */
export function popInExtensionSidebar(): void {
  popIn?.();
}

/** @internal Resets the layout between tests; `keepStorage` stands for a new page load. */
export function resetExtensionSidebarPresentationForTests({ keepStorage = false } = {}): void {
  picks.clear();
  openPlacementSource = undefined;
  floatingOverride = false;
  if (!keepStorage) {
    store.delete(PRESENTATION_LOCAL_STORAGE_KEY);
    store.delete(LEGACY_PRESENTATION_LOCAL_STORAGE_KEY);
    store.delete(DOCK_SIDE_LOCAL_STORAGE_KEY);
  }
  floatingHolds.clear();
  listeners.clear();
  collapseListeners.clear();
  floatingHeightOptions = null;
  popOutListeners.clear();
  popIn = undefined;
  closeListeners.clear();
}
