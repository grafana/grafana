// Deliberately free of React: the rules for which sidebars are open together and where each one shows, so the
// provider only holds the result.

import {
  type ExtensionSidebarDockSide,
  type ExtensionSidebarPresentation,
  resolveExtensionSidebarDockSide,
  resolveExtensionSidebarPresentation,
} from './extensionSidebarLayout';
import { getComponentMetaFromComponentId } from './extensionSidebarUtils';

/** Where an open sidebar shows: docked on an edge of the page, or floating over it. */
export type Slot = 'left' | 'right' | 'bottom' | 'floating';

/**
 * An open sidebar and the slot it holds. The slot is the only truth for where an open sidebar shows: the layout's
 * picks only say where a plugin's sidebar opens next.
 */
export interface SlotEntry {
  componentId: string;
  props?: Record<string, unknown>;
  slot: Slot;
}

/** The open sidebars, the newest last. */
export type SlotList = readonly SlotEntry[];

/** What decides where a sidebar may show. */
export interface SlotEnv {
  /** `grafana.extensionSidebarFloating`. */
  canFloat: boolean;
  /** `grafana.extensionSidebarPlacements`, which needs floating's flag too. */
  canPlace: boolean;
  /** The Composer override floats the sidebars that can float, whatever was picked. */
  override: boolean;
  /** Where a plugin's sidebar opens next, before the flags and the override apply. */
  picks: (pluginId: string | undefined) => {
    presentation: ExtensionSidebarPresentation;
    dockSide: ExtensionSidebarDockSide;
  };
}

/** What may be open together, whatever the slots allow. */
export interface SlotPolicy {
  /** The most sidebars open at once. */
  cap: number;
}

/** One sidebar at a time: opening one replaces the one that was open. */
export const SINGLE_PANEL_POLICY: SlotPolicy = { cap: 1 };

type Admit = { kind: 'place' } | { kind: 'evict'; ids: string[] };

/** What a slot allows. `admit` is only asked while the slot is full. */
interface SlotHandler {
  capacity: number;
  available: (pluginId: string | undefined, env: SlotEnv) => boolean;
  admit: (entry: SlotEntry, holders: SlotEntry[], env: SlotEnv) => Admit;
}

const pluginOf = (componentId: string) => getComponentMetaFromComponentId(componentId)?.pluginId;

// Both rules are main's own, so the slots allow what the layout always allowed.
const canFloatHere = (pluginId: string | undefined, env: SlotEnv) =>
  resolveExtensionSidebarPresentation('floating', env.canFloat, pluginId, env.override) === 'floating';
const canDockOnSide = (pluginId: string | undefined, env: SlotEnv) =>
  resolveExtensionSidebarDockSide('left', env.canPlace, pluginId) === 'left';

const evictHolders = (holders: SlotEntry[]): Admit => ({ kind: 'evict', ids: holders.map((h) => h.componentId) });

/** An edge holds one sidebar: a sidebar that opens, is restored or is moved onto a held edge takes it over. */
function edgeHandler(available: SlotHandler['available']): SlotHandler {
  return { capacity: 1, available, admit: (_entry, holders) => evictHolders(holders) };
}

const registry: Record<Slot, SlotHandler> = {
  right: edgeHandler(() => true),
  left: edgeHandler(canDockOnSide),
  bottom: edgeHandler(canDockOnSide),
  // One floating sidebar, so a plugin never floats two.
  floating: { capacity: 1, available: canFloatHere, admit: (_entry, holders) => evictHolders(holders) },
};

/** The slot a plugin's sidebar opens in: its picks under the flags and the override, as the layout resolves them. */
export function placementFor(pluginId: string | undefined, env: SlotEnv): Slot {
  const { presentation, dockSide } = env.picks(pluginId);
  return resolveExtensionSidebarPresentation(presentation, env.canFloat, pluginId, env.override) === 'floating'
    ? 'floating'
    : resolveExtensionSidebarDockSide(dockSide, env.canPlace, pluginId);
}

/**
 * Puts `entry` in its slot, taking it over from what holds it: as the newest, or with `inPlace` where it already is
 * in the list. `undefined` when its slot is not available.
 */
function admit(list: SlotList, entry: SlotEntry, env: SlotEnv, inPlace = false): SlotList | undefined {
  const handler = registry[entry.slot];
  if (!handler.available(pluginOf(entry.componentId), env)) {
    return undefined;
  }
  const index = list.findIndex((other) => other.componentId === entry.componentId);
  const others = list.filter((other) => other.componentId !== entry.componentId);
  const holders = others.filter((other) => other.slot === entry.slot);
  const verdict: Admit = holders.length < handler.capacity ? { kind: 'place' } : handler.admit(entry, holders, env);
  const kept = verdict.kind === 'evict' ? others.filter((other) => !verdict.ids.includes(other.componentId)) : others;
  if (!inPlace || index < 0) {
    return [...kept, entry];
  }
  const at = list.slice(0, index).filter((other) => kept.includes(other)).length;
  return [...kept.slice(0, at), entry, ...kept.slice(at)];
}

/**
 * Opens `entry` as the newest, taking its slot from what holds it. Only then, if the list is over the cap, do the
 * oldest close, so a sidebar the slot already displaced does not cost a second one its place.
 */
function open(list: SlotList, entry: SlotEntry, env: SlotEnv, policy: SlotPolicy): SlotList | undefined {
  const placed = admit(
    list.filter((other) => other.componentId !== entry.componentId),
    entry,
    env
  );
  return placed && placed.slice(Math.max(0, placed.length - policy.cap));
}

/** Puts `entry` in `slot`, as the newest or in place; unchanged if nothing takes it there. */
function relocate(list: SlotList, entry: SlotEntry, slot: Slot, env: SlotEnv, inPlace = false): SlotList {
  return admit(list, { ...entry, slot }, env, inPlace) ?? list;
}

export type SlotAction =
  | { type: 'open'; componentId: string; props?: Record<string, unknown> }
  /** Without an id, whatever is open. */
  | { type: 'close'; componentId?: string }
  /** The user or the plugin moved `pluginId`'s sidebar: to `to`, which its picks now resolve to. */
  | { type: 'move'; pluginId: string; to: Slot }
  /** The plugins' offers are known: whatever they do not offer closes. */
  | { type: 'offered'; isOffered: (componentId: string) => boolean }
  /** The sidebars a page load had open, oldest first. */
  | { type: 'restore'; componentIds: string[] }
  /** A flag changed: every sidebar goes where its picks now put it. */
  | { type: 'env' }
  | { type: 'override'; on: boolean };

function apply(list: SlotList, action: SlotAction, env: SlotEnv, policy: SlotPolicy): SlotList {
  switch (action.type) {
    case 'open': {
      const slot = placementFor(pluginOf(action.componentId), env);
      return open(list, { componentId: action.componentId, props: action.props, slot }, env, policy) ?? list;
    }
    case 'close':
      return list.filter((entry) => action.componentId !== undefined && entry.componentId !== action.componentId);
    case 'move':
      return list
        .filter((entry) => pluginOf(entry.componentId) === action.pluginId)
        .reduce((acc, entry) => {
          // While the override floats it, the sidebar stays put: a move only changes the picks, which the end of the
          // override reads. A slot that is not available yet under these flags falls back to where the picks put it.
          if (env.override && canFloatHere(action.pluginId, env)) {
            return acc;
          }
          const slot = registry[action.to].available(action.pluginId, env)
            ? action.to
            : placementFor(action.pluginId, env);
          return relocate(acc, entry, slot, env);
        }, list);
    case 'offered':
      return list.filter((entry) => action.isOffered(entry.componentId));
    case 'restore':
      return action.componentIds.reduce<SlotList>((acc, componentId) => {
        const slot = placementFor(pluginOf(componentId), env);
        return open(acc, { componentId, slot }, env, policy) ?? acc;
      }, []);
    case 'env':
      return list.reduce<SlotList>((acc, entry) => {
        const slot = placementFor(pluginOf(entry.componentId), env);
        return open(acc, { ...entry, slot }, env, policy) ?? acc;
      }, []);
    case 'override': {
      const next = { ...env, override: action.on };
      // In place, so the override changes where a sidebar shows and nothing about which is newest.
      return list.reduce((acc, entry) => {
        const pluginId = pluginOf(entry.componentId);
        if (!canFloatHere(pluginId, { ...next, override: true })) {
          return acc;
        }
        const slot = action.on ? 'floating' : placementFor(pluginId, next);
        return slot === entry.slot ? acc : relocate(acc, entry, slot, next, true);
      }, list);
    }
  }
}

/**
 * Returns `list` when it keeps the rules, else the list without what breaks them, the older entry first: at most
 * one entry per component, at most `capacity` entries in a slot and `policy.cap` in all, and every slot available now.
 */
export function check(list: SlotList, env: SlotEnv, policy: SlotPolicy): SlotList {
  const kept: SlotEntry[] = [];
  for (const entry of [...list].reverse()) {
    const handler = registry[entry.slot];
    const fits =
      kept.length < policy.cap &&
      kept.every((other) => other.componentId !== entry.componentId) &&
      kept.filter((other) => other.slot === entry.slot).length < handler.capacity &&
      handler.available(pluginOf(entry.componentId), env);
    if (fits) {
      kept.unshift(entry);
    }
  }
  return isSame(kept, list) ? list : kept;
}

const isSame = (a: SlotList, b: SlotList) =>
  a.length === b.length &&
  a.every((x, i) => x.componentId === b[i].componentId && x.slot === b[i].slot && x.props === b[i].props);

/** The open sidebars after `action`: always a list that passes `check`, and `list` itself when nothing changed. */
export function reduce(
  list: SlotList,
  action: SlotAction,
  env: SlotEnv,
  policy: SlotPolicy = SINGLE_PANEL_POLICY
): SlotList {
  const next = check(apply(list, action, env, policy), env, policy);
  return isSame(next, list) ? list : next;
}

/** The open sidebars by where they show. */
export interface SlotView {
  left?: SlotEntry;
  right?: SlotEntry;
  bottom?: SlotEntry;
  floating: SlotEntry[];
}

export function selectByLocation(list: SlotList): SlotView {
  const view: SlotView = { floating: [] };
  for (const entry of list) {
    if (entry.slot === 'floating') {
      view.floating.push(entry);
    } else {
      view[entry.slot] = entry;
    }
  }
  return view;
}
