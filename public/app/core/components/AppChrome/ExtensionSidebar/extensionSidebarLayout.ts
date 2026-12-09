import { store } from '@grafana/data';
import { reportInteraction } from '@grafana/runtime';
import { FlagKeys, getFeatureFlagClient } from '@grafana/runtime/internal';

import { MIN_EXTENSION_SIDEBAR_WIDTH } from './constants';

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
const FLOATING_EXTENSION_SIDEBAR_PLUGINS = ['grafana-assistant-app', 'grafana-pathfinder-app'];

/**
 * Plugins that may dock on the left or at the bottom as well as on the right, and move there through the restricted
 * `extensionSidebar` API. Each remembers its own side. Any other sidebar plugin always docks on the right.
 */
const DOCK_SIDE_EXTENSION_SIDEBAR_PLUGINS = ['grafana-assistant-app', 'grafana-pathfinder-app'];

/**
 * The plugin whose side and layout the unscoped functions and the older storage keys hold: the Assistant, the one
 * plugin the sidebar placed before more than one could be open. Every other plugin's lives under its own id. Only its
 * sidebar floats for an override (Composer) or hides for a page's hold.
 */
const DEFAULT_PLACEMENT_PLUGIN = FLOATING_EXTENSION_SIDEBAR_PLUGINS[0];

function supportsFloating(pluginId: string | undefined): boolean {
  return pluginId !== undefined && FLOATING_EXTENSION_SIDEBAR_PLUGINS.includes(pluginId);
}

function supportsDockSide(pluginId: string | undefined): boolean {
  return pluginId !== undefined && DOCK_SIDE_EXTENSION_SIDEBAR_PLUGINS.includes(pluginId);
}

/** Whether `pluginId` may dock on the left or at the bottom as well as on the right. */
export function canChooseExtensionSidebarDockSide(pluginId: string | undefined): boolean {
  return supportsDockSide(pluginId);
}

/**
 * Whether `pluginId` may float on this page: the Assistant whenever it draws its floating surface, any other plugin
 * only while placements are on, so with them off the Assistant is the only one that floats, as before.
 */
function floatsHere(pluginId: string | undefined): boolean {
  return supportsFloating(pluginId) && (pluginId === DEFAULT_PLACEMENT_PLUGIN || canPlaceExtensionSidebar());
}

/** Whether `pluginId`'s sidebar may float now: it can float here and `grafana.extensionSidebarFloating` is on. */
export function canPluginFloatExtensionSidebar(pluginId: string | undefined): boolean {
  return floatsHere(pluginId) && canFloatExtensionSidebar();
}

/** Whether `pluginId` draws its own floating surface and can float. */
export function isFloatingExtensionSidebarPlugin(pluginId: string | undefined): boolean {
  return supportsFloating(pluginId);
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
 */
let requested: ExtensionSidebarPresentation | undefined;
let floatingOverride = false;
const listeners = new Set<() => void>();
const closeListeners = new Set<(pluginId: string | undefined) => void>();

/** Counts changes to any plugin's requested layout, so React can tell that one changed. */
let layoutVersion = 0;

/** For `useSyncExternalStore`: changes whenever a requested presentation or dock side does. */
export function getExtensionSidebarLayoutVersion(): number {
  return layoutVersion;
}

/** The plugin whose sidebar moved last, and the layout version it moved at. */
let lastMoved: { pluginId: string; version: number } | undefined;

/**
 * The plugin whose sidebar the user or the plugin moved last, while nothing has changed since. A sidebar moved onto
 * another's edge takes it over, as one opened there does.
 */
export function getLastMovedExtensionSidebarPlugin(): { pluginId: string; version: number } | undefined {
  return lastMoved;
}

function markMoved(pluginId: string) {
  lastMoved = { pluginId, version: layoutVersion + 1 };
}

function notify() {
  layoutVersion++;
  listeners.forEach((listener) => listener());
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
 * it up: `grafana.extensionSidebarPlacements`, on top of floating's flag, which the other edges need. It does not
 * allow a second sidebar open: see `canHaveMultipleExtensionSidebars`.
 */
export function canPlaceExtensionSidebar(): boolean {
  return (
    canFloatExtensionSidebar() &&
    getFeatureFlagClient().getBooleanValue(FlagKeys.GrafanaExtensionSidebarPlacements, false)
  );
}

/** Whether two sidebars may be open at once: `grafana.extensionSidebarMultiple`, on top of the two flags above. */
export function canHaveMultipleExtensionSidebars(): boolean {
  return (
    canPlaceExtensionSidebar() &&
    getFeatureFlagClient().getBooleanValue(FlagKeys.GrafanaExtensionSidebarMultiple, false)
  );
}

/**
 * Sets `pluginId`'s requested layout, for every page; without a plugin, the Assistant's. Floating is ignored while
 * `canFloatExtensionSidebar()` is false. Docking the Assistant also turns the override off: the user's choice wins,
 * and whatever turned it on carries on docked.
 */
export function setExtensionSidebarPresentation(
  presentation: ExtensionSidebarPresentation,
  pluginId: string = DEFAULT_PLACEMENT_PLUGIN
): void {
  if (presentation === 'floating' && !canFloatExtensionSidebar()) {
    return;
  }
  const isDefault = pluginId === DEFAULT_PLACEMENT_PLUGIN;
  const endsOverride = isDefault && presentation === 'docked' && floatingOverride;
  const from = getRequestedExtensionSidebarPresentation(pluginId);
  if (presentation === from && !endsOverride) {
    return;
  }
  if (endsOverride) {
    floatingOverride = false;
  }
  if (presentation !== from) {
    markMoved(pluginId);
    try {
      if (isDefault) {
        requested = presentation;
        store.set(PRESENTATION_LOCAL_STORAGE_KEY, presentation);
        store.delete(LEGACY_PRESENTATION_LOCAL_STORAGE_KEY);
      } else {
        requestedByPlugin = { ...getRequestedPresentationByPlugin(), [pluginId]: presentation };
        store.setObject(PRESENTATION_BY_PLUGIN_LOCAL_STORAGE_KEY, requestedByPlugin);
      }
    } catch {
      // Kept for this page load only.
    }
    reportInteraction('grafana_extension_sidebar_presentation_changed', { from, to: presentation, pluginId });
  }
  notify();
}

/** The layout each plugin other than the Assistant last asked for, as `{ [pluginId]: presentation }`. */
const PRESENTATION_BY_PLUGIN_LOCAL_STORAGE_KEY = 'grafana.navigation.extensionSidebarPresentationByPlugin';

let requestedByPlugin: Record<string, ExtensionSidebarPresentation> | undefined;

function getRequestedPresentationByPlugin(): Record<string, ExtensionSidebarPresentation> {
  if (!requestedByPlugin) {
    try {
      const stored: unknown = store.getObject(PRESENTATION_BY_PLUGIN_LOCAL_STORAGE_KEY, {});
      requestedByPlugin =
        stored && typeof stored === 'object'
          ? Object.fromEntries(Object.entries(stored).filter((entry) => isPresentation(entry[1])))
          : {};
    } catch {
      requestedByPlugin = {};
    }
  }
  return requestedByPlugin;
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
 * that supports it, and then while the override (the Assistant's only) is on or while the flag allows the requested
 * floating.
 */
export function resolveExtensionSidebarPresentation(
  requestedPresentation: ExtensionSidebarPresentation,
  canFloat: boolean,
  pluginId: string | undefined,
  floatingOverridden = false
): ExtensionSidebarPresentation {
  const overridden = floatingOverridden && pluginId === DEFAULT_PLACEMENT_PLUGIN;
  return floatsHere(pluginId) && (overridden || (canFloat && requestedPresentation === 'floating'))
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
 * `pluginId`'s requested layout, before the feature flag and the override apply; without a plugin, the Assistant's.
 * Another plugin docks until it asks to float.
 */
export function getRequestedExtensionSidebarPresentation(
  pluginId: string = DEFAULT_PLACEMENT_PLUGIN
): ExtensionSidebarPresentation {
  if (pluginId === DEFAULT_PLACEMENT_PLUGIN) {
    requested ??= loadRequested();
    return requested;
  }
  return getRequestedPresentationByPlugin()[pluginId] ?? 'docked';
}

/**
 * Whether `pluginId` is the Assistant: the plugin core's own sidebar controls (the Chat button, its pop-out, the
 * override and the holds) are for.
 */
export function isDefaultExtensionSidebarPlugin(pluginId: string | undefined): boolean {
  return pluginId === DEFAULT_PLACEMENT_PLUGIN;
}

/** Whether a page's hold hides `pluginId`'s floating sidebar: only the Assistant's, for a page's own prompt. */
export function isHeldByFloatingHolds(pluginId: string | undefined): boolean {
  return isDefaultExtensionSidebarPlugin(pluginId);
}

/** Where `pluginId`'s floating sidebar remembers its position and width: the older keys for the Assistant. */
export function getFloatingStorageKey(baseKey: string, pluginId: string | undefined): string {
  return pluginId === undefined || pluginId === DEFAULT_PLACEMENT_PLUGIN ? baseKey : `${baseKey}.${pluginId}`;
}

/**
 * Which edge of the page content the docked sidebar sits on. `left` puts it between the nav and the page, and
 * `bottom` below the page, past the nav. Both need `canPlaceExtensionSidebar()`.
 */
export type ExtensionSidebarDockSide = 'left' | 'right' | 'bottom';

const DOCK_SIDE_LOCAL_STORAGE_KEY = 'grafana.navigation.extensionSidebarDockSide';
/** The side each plugin other than the floating one last docked on, as `{ [pluginId]: side }`. */
const DOCK_SIDE_BY_PLUGIN_LOCAL_STORAGE_KEY = 'grafana.navigation.extensionSidebarDockSideByPlugin';

/**
 * The side core opened each plugin on because the edge it would take was held, as `{ [pluginId]: side }`: the edge
 * opposite the other docked sidebar, so opening one never closes another. It wins over the side the plugin would
 * take until the plugin opens again with that edge free, or the user moves it.
 */
const AUTOMATIC_DOCK_SIDE_BY_PLUGIN_LOCAL_STORAGE_KEY = 'grafana.navigation.extensionSidebarAutomaticDockSideByPlugin';

/** The Assistant's chosen side: `null` while it has none, `undefined` until read. */
let requestedDockSide: ExtensionSidebarDockSide | null | undefined;
let requestedDockSideByPlugin: Record<string, ExtensionSidebarDockSide> | undefined;
let automaticDockSideByPlugin: Record<string, ExtensionSidebarDockSide> | undefined;

function isDockSide(value: unknown): value is ExtensionSidebarDockSide {
  return value === 'left' || value === 'right' || value === 'bottom';
}

function loadRequestedDockSide(): ExtensionSidebarDockSide | null {
  try {
    const stored = store.get(DOCK_SIDE_LOCAL_STORAGE_KEY);
    return isDockSide(stored) ? stored : null;
  } catch {
    // Blocked storage throws on access; dock where the sidebar always docked.
    return null;
  }
}

function loadDockSideMap(key: string): Record<string, ExtensionSidebarDockSide> {
  try {
    const stored: unknown = store.getObject(key, {});
    if (!stored || typeof stored !== 'object') {
      return {};
    }
    return Object.fromEntries(Object.entries(stored).filter((entry) => isDockSide(entry[1])));
  } catch {
    return {};
  }
}

/** The side the user picked for `pluginId`, if any: from the menu, a shortcut, a drag or the plugin's own controls. */
function getChosenDockSide(pluginId: string): ExtensionSidebarDockSide | undefined {
  if (pluginId === DEFAULT_PLACEMENT_PLUGIN) {
    if (requestedDockSide === undefined) {
      requestedDockSide = loadRequestedDockSide();
    }
    return requestedDockSide ?? undefined;
  }
  return getRequestedDockSideByPlugin()[pluginId];
}

function getAutomaticDockSideByPlugin(): Record<string, ExtensionSidebarDockSide> {
  automaticDockSideByPlugin ??= loadDockSideMap(AUTOMATIC_DOCK_SIDE_BY_PLUGIN_LOCAL_STORAGE_KEY);
  return automaticDockSideByPlugin;
}

/**
 * Docks `pluginId` on `side` instead of its preferred edge, or back on that edge (`undefined`): how core opens a
 * plugin opposite another docked one. Not a move: it never takes over another sidebar's edge.
 */
export function setAutomaticExtensionSidebarDockSide(
  pluginId: string,
  side: ExtensionSidebarDockSide | undefined
): void {
  const current = getAutomaticDockSideByPlugin();
  if (current[pluginId] === side) {
    return;
  }
  const { [pluginId]: _previous, ...rest } = current;
  automaticDockSideByPlugin = side ? { ...rest, [pluginId]: side } : rest;
  try {
    store.setObject(AUTOMATIC_DOCK_SIDE_BY_PLUGIN_LOCAL_STORAGE_KEY, automaticDockSideByPlugin);
  } catch {
    // Kept for this page load only.
  }
  notify();
}

/**
 * The side `pluginId` last docked on, before the feature flag applies. Without a plugin, the floating plugin's: the
 * side the older single sidebar had.
 */
export function getRequestedExtensionSidebarDockSide(
  pluginId: string = DEFAULT_PLACEMENT_PLUGIN
): ExtensionSidebarDockSide {
  return getAutomaticDockSideByPlugin()[pluginId] ?? getPreferredExtensionSidebarDockSide(pluginId);
}

/** The side `pluginId` docks on when its edge is free: the one the user last picked, else the right. */
export function getPreferredExtensionSidebarDockSide(
  pluginId: string = DEFAULT_PLACEMENT_PLUGIN
): ExtensionSidebarDockSide {
  return getChosenDockSide(pluginId) ?? 'right';
}

/**
 * The side `pluginId`'s docked sidebar shows on: the requested one while placements are allowed, for a plugin that
 * may choose its side; else the right. Any other plugin has no controls to move it back with.
 */
export function resolveExtensionSidebarDockSide(
  requestedSide: ExtensionSidebarDockSide,
  canPlace: boolean,
  pluginId: string | undefined
): ExtensionSidebarDockSide {
  return canPlace && supportsDockSide(pluginId) ? requestedSide : 'right';
}

/**
 * Sets the side `pluginId`'s sidebar docks on, for every page; its next dock, by drag or by the extension, uses it.
 * Without a plugin, the floating plugin's.
 */
export function setExtensionSidebarDockSide(
  side: ExtensionSidebarDockSide,
  pluginId: string = DEFAULT_PLACEMENT_PLUGIN
): void {
  const from = getRequestedExtensionSidebarDockSide(pluginId);
  // Docking again where it shows (as `setPresentation('docked')` does) is not a pick: core may still move it.
  if (side === from) {
    return;
  }
  markMoved(pluginId);
  // A move is the user's pick: it replaces wherever core opened the plugin.
  if (getAutomaticDockSideByPlugin()[pluginId] !== undefined) {
    const { [pluginId]: _opened, ...rest } = getAutomaticDockSideByPlugin();
    automaticDockSideByPlugin = rest;
    try {
      store.setObject(AUTOMATIC_DOCK_SIDE_BY_PLUGIN_LOCAL_STORAGE_KEY, rest);
    } catch {
      // Kept for this page load only.
    }
  }
  try {
    if (pluginId === DEFAULT_PLACEMENT_PLUGIN) {
      requestedDockSide = side;
      store.set(DOCK_SIDE_LOCAL_STORAGE_KEY, side);
    } else {
      requestedDockSideByPlugin = { ...getRequestedDockSideByPlugin(), [pluginId]: side };
      store.setObject(DOCK_SIDE_BY_PLUGIN_LOCAL_STORAGE_KEY, requestedDockSideByPlugin);
    }
  } catch {
    // Kept for this page load only.
  }
  reportInteraction('grafana_extension_sidebar_dock_side_changed', { from, to: side, pluginId });
  notify();
}

function getRequestedDockSideByPlugin(): Record<string, ExtensionSidebarDockSide> {
  requestedDockSideByPlugin ??= loadDockSideMap(DOCK_SIDE_BY_PLUGIN_LOCAL_STORAGE_KEY);
  return requestedDockSideByPlugin;
}

/** Where the open sidebar shows: docked on an edge of the page, or floating over it. */
export type ExtensionSidebarPlacement = ExtensionSidebarDockSide | 'floating';

/**
 * Where `pluginId`'s sidebar shows, or opens while it is closed. The one place the presentation and the dock side
 * combine, for core's own controls and the extension's alike.
 */
export function getExtensionSidebarPlacement(pluginId: string | undefined): ExtensionSidebarPlacement {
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
 * Where the sidebar of an extension that supports floating shows: what the restricted API reports, since only such
 * an extension has controls that move it. Any other always docks on the right.
 */
export function getFloatingExtensionSidebarPlacement(): ExtensionSidebarPlacement {
  return getExtensionSidebarPlacement(FLOATING_EXTENSION_SIDEBAR_PLUGINS[0]);
}

/**
 * What moved the sidebar: the Chat button's menu, one of its keyboard shortcuts, the extension through the restricted
 * API, or a drag of the sidebar itself.
 */
export type ExtensionSidebarPlacementSource = 'chat_menu' | 'shortcut' | 'plugin' | 'drag';

/**
 * Moves `pluginId`'s sidebar, for every page: floating over the page, or docked on that edge. Only a plugin that
 * supports floating floats. Reports the move once, with what made it, when the sidebar ends up somewhere else.
 * Without a plugin, it moves the floating plugin's.
 */
export function setExtensionSidebarPlacement(
  placement: ExtensionSidebarPlacement,
  source: ExtensionSidebarPlacementSource,
  pluginId: string = DEFAULT_PLACEMENT_PLUGIN
): void {
  if (placement === 'floating' && !floatsHere(pluginId)) {
    return;
  }
  const previous = getExtensionSidebarPlacement(pluginId);
  if (placement === 'floating') {
    setExtensionSidebarPresentation('floating', pluginId);
  } else {
    // The side first, so the sidebar never shows docked on the other one.
    setExtensionSidebarDockSide(placement, pluginId);
    if (supportsFloating(pluginId)) {
      setExtensionSidebarPresentation('docked', pluginId);
    }
  }
  const next = getExtensionSidebarPlacement(pluginId);
  if (next !== previous) {
    reportInteraction('grafana_extension_sidebar_placement_changed', {
      placement: next,
      previous_placement: previous,
      source,
      pluginId,
    });
  }
}

/**
 * Whether the sidebar may hold more than one plugin at once: one per edge, and floating beside them. Needs what the
 * left and bottom docks need.
 */
export function canOpenMultipleExtensionSidebars(): boolean {
  return canPlaceExtensionSidebar();
}

/** For `useSyncExternalStore`. */
export function subscribeToExtensionSidebarPresentation(listener: () => void): () => void {
  listeners.add(listener);
  return () => {
    listeners.delete(listener);
  };
}

/**
 * Calls `listener` whenever an open extension sidebar closes, or its component is replaced by another one, with the
 * plugin whose sidebar closed. Returns an unsubscribe. For whatever lives only while a sidebar shows, such as a
 * Composer session.
 */
export function onExtensionSidebarClosed(listener: (pluginId: string | undefined) => void): () => void {
  closeListeners.add(listener);
  return () => {
    closeListeners.delete(listener);
  };
}

/** @internal Called by `ExtensionSidebarContextProvider` when `pluginId`'s sidebar closes. */
export function notifyExtensionSidebarClosed(pluginId?: string): void {
  [...closeListeners].forEach((listener) => listener(pluginId));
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
/**
 * A request to collapse the floating sidebar: `drag` when the user dragged it to the bottom edge, `resize` when they
 * resized it down to the extension's collapsed height; and whether the pointer or the keyboard asked.
 */
export interface FloatingExtensionSidebarCollapseRequest {
  method: 'drag' | 'resize';
  input: 'pointer' | 'keyboard';
}

/**
 * Who wants to hear that the user asked to collapse a plugin's floating sidebar, by plugin. Module state for the same
 * reason.
 */
const collapseListeners = new Map<string, Set<(request: FloatingExtensionSidebarCollapseRequest) => void>>();

/** Subscribes to requests to collapse `pluginId`'s floating sidebar (the Assistant's without one); returns the unsubscribe. */
export function subscribeToFloatingExtensionSidebarCollapse(
  listener: (request: FloatingExtensionSidebarCollapseRequest) => void,
  pluginId: string = DEFAULT_PLACEMENT_PLUGIN
): () => void {
  const listeners = collapseListeners.get(pluginId) ?? new Set();
  listeners.add(listener);
  collapseListeners.set(pluginId, listeners);
  return () => {
    listeners.delete(listener);
  };
}

/** Whether anything listens for collapse requests; extensions listen only while there is something to collapse. */
export function canCollapseFloatingExtensionSidebar(pluginId: string = DEFAULT_PLACEMENT_PLUGIN): boolean {
  return (collapseListeners.get(pluginId)?.size ?? 0) > 0;
}

/** Asks `pluginId`'s floating sidebar (the Assistant's without one) to collapse. */
export function collapseFloatingExtensionSidebar(
  request: FloatingExtensionSidebarCollapseRequest = { method: 'drag', input: 'pointer' },
  pluginId: string = DEFAULT_PLACEMENT_PLUGIN
): void {
  collapseListeners.get(pluginId)?.forEach((listener) => listener(request));
  reportInteraction('grafana_extension_sidebar_floating_collapsed', { method: request.method, pluginId });
}

/** The floating heights the sidebar's extension declared with `setSizing`. */
export interface FloatingExtensionSidebarHeightOptions {
  minHeight: number;
  collapsedHeight?: number;
}

/**
 * The floating heights each plugin declared, by plugin: while a plugin declares none, core shows no top or corner
 * handle on its floating sidebar and leaves the height to it. Module state for the same reason as the layout.
 */
const floatingHeightOptions = new Map<string, FloatingExtensionSidebarHeightOptions>();

/**
 * Sets the floating heights `pluginId` (the Assistant without one) declared. A call that changes nothing notifies no
 * one.
 */
export function setFloatingExtensionSidebarHeightOptions(
  options: FloatingExtensionSidebarHeightOptions | null,
  pluginId: string = DEFAULT_PLACEMENT_PLUGIN
): void {
  const current = floatingHeightOptions.get(pluginId);
  // The extension calls this whenever its surface resizes, which a resize itself does.
  if (options?.minHeight === current?.minHeight && options?.collapsedHeight === current?.collapsedHeight) {
    return;
  }
  if (options) {
    floatingHeightOptions.set(pluginId, options);
  } else {
    floatingHeightOptions.delete(pluginId);
  }
  notify();
}

/**
 * The floating heights `pluginId` (the Assistant without one) declared. Subscribe with
 * `subscribeToExtensionSidebarPresentation`.
 */
export function getFloatingExtensionSidebarHeightOptions(
  pluginId: string = DEFAULT_PLACEMENT_PLUGIN
): FloatingExtensionSidebarHeightOptions | null {
  return floatingHeightOptions.get(pluginId) ?? null;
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
  requested = undefined;
  requestedDockSide = undefined;
  requestedDockSideByPlugin = undefined;
  automaticDockSideByPlugin = undefined;
  requestedByPlugin = undefined;
  lastMoved = undefined;
  floatingOverride = false;
  if (!keepStorage) {
    store.delete(PRESENTATION_LOCAL_STORAGE_KEY);
    store.delete(LEGACY_PRESENTATION_LOCAL_STORAGE_KEY);
    store.delete(DOCK_SIDE_LOCAL_STORAGE_KEY);
    store.delete(DOCK_SIDE_BY_PLUGIN_LOCAL_STORAGE_KEY);
    store.delete(AUTOMATIC_DOCK_SIDE_BY_PLUGIN_LOCAL_STORAGE_KEY);
    store.delete(PRESENTATION_BY_PLUGIN_LOCAL_STORAGE_KEY);
  }
  floatingHolds.clear();
  listeners.clear();
  collapseListeners.clear();
  floatingHeightOptions.clear();
  popOutListeners.clear();
  popIn = undefined;
  closeListeners.clear();
}

/**
 * The widths two side docks take so together they stay within `budget`. The infringing side, the one that just opened
 * or moved, takes the minimum; the other gives up only what is still missing, down to the minimum. Past that the docks
 * stay at the minimum.
 */
export function fitDockedWidths({
  left,
  right,
  budget,
  infringing,
}: {
  left: number;
  right: number;
  budget: number;
  infringing: 'left' | 'right';
}): { left: number; right: number } {
  if (left + right <= budget) {
    return { left, right };
  }
  const own = Math.min(infringing === 'left' ? left : right, MIN_EXTENSION_SIDEBAR_WIDTH);
  const other = Math.max(Math.min(infringing === 'left' ? right : left, budget - own), MIN_EXTENSION_SIDEBAR_WIDTH);
  return infringing === 'left' ? { left: own, right: other } : { left: other, right: own };
}
