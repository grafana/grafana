import { ALL_VARIABLE_VALUE } from 'app/features/variables/constants';

export const ALERTS_FILTER_STORAGE_KEY = 'grafana.home.alerts.filter';
export const INCIDENTS_FILTER_STORAGE_KEY = 'grafana.home.incidents.filter';

/**
 * A homepage filter selection, read with resolveFilterScope. A plain string so localStorage
 * and the Combobox can hold it as-is.
 */
export type FilterSelection = string;

/** Sentinel for an explicit "All" pick; never a real option value. */
export const ALL_SCOPE = ALL_VARIABLE_VALUE;

/** One label value a homepage filter can pick, e.g. `team` = `platform`. */
interface FilterLabel {
  key: string;
  value: string;
}

/** What a selection filters by. Parsed in one place so the list, its empty message and the dropdown agree. */
export type FilterScope = { kind: 'default' } | { kind: 'all' } | { kind: 'label'; label: FilterLabel };

// The first ':' separates key from value, so a key holding one can't be read back.
const FILTER_SEPARATOR = ':';

/** Whether a label can be stored as a selection and read back unchanged. */
export function canEncodeFilterLabel({ key }: FilterLabel): boolean {
  return !key.includes(FILTER_SEPARATOR);
}

export function encodeFilterLabel({ key, value }: FilterLabel): string {
  return `${key}${FILTER_SEPARATOR}${value}`;
}

/**
 * A picked label as the empty messages name it, e.g. `severity=critical`. The key has to
 * show there, since a value like `critical` alone could belong to any label.
 */
export function formatFilterLabel({ key, value }: FilterLabel): string {
  return `${key}=${value}`;
}

/**
 * What a list holds while no label is picked, and whether there is a wider pick:
 * - `everything`: every alert or incident; the unfiltered default already means all.
 * - `your-teams`: those of the viewer's teams by default, with everything as an explicit pick.
 * - `your-teams-only`: only those of the viewer's teams; there is nothing wider to pick.
 * - `nothing-owned`: only those of the viewer's teams, and nothing tells theirs apart, so the list is empty.
 */
export type ListScope = 'everything' | 'your-teams' | 'your-teams-only' | 'nothing-owned';

/**
 * The scope of a list, given whether it holds only what is the viewer's teams' own (`exclusive`)
 * and whether anything tells theirs apart (`hasOwn`).
 */
export function listScopeOf(exclusive: boolean, hasOwn: boolean): ListScope {
  if (exclusive) {
    return hasOwn ? 'your-teams-only' : 'nothing-owned';
  }
  return hasOwn ? 'your-teams' : 'everything';
}

/** Whether everything can be picked on a list of `scope`. A scope not known yet rules nothing out. */
export function offersAll(scope: ListScope | undefined): boolean {
  return scope !== 'your-teams-only' && scope !== 'nothing-owned';
}

/**
 * The scope a homepage filter selection names on a list of `listScope`: '' is the default ("your
 * teams" where the list has such a scope, everything otherwise), ALL_SCOPE an explicit org-wide
 * pick, and `key:value` one picked label (e.g. `team:platform`, `severity:critical`).
 * A stored value that names no label, e.g. one edited by hand, falls back to the default. So does
 * a stored pick of everything on a list that has nothing wider than its default.
 */
export function resolveFilterScope(selection: FilterSelection, listScope: ListScope | undefined): FilterScope {
  if (selection === ALL_SCOPE) {
    return offersAll(listScope) ? { kind: 'all' } : { kind: 'default' };
  }
  const separatorIndex = selection.indexOf(FILTER_SEPARATOR);
  if (separatorIndex <= 0) {
    return { kind: 'default' };
  }
  return {
    kind: 'label',
    label: { key: selection.slice(0, separatorIndex), value: selection.slice(separatorIndex + 1) },
  };
}
