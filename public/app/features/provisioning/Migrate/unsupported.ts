import { t } from '@grafana/i18n';
import { type IconName } from '@grafana/ui';

/** A folder's place in the folder tree. */
export interface FolderRef {
  uid: string;
  parentUid?: string;
}

/**
 * Resource kinds that the folder /counts API reports and the migration cannot move. Keys are the
 * normalized resource names `getParsedCounts` returns. Folders and dashboards are left out on
 * purpose: they are what the migration moves.
 */
const COUNTED_KINDS = {
  alertrules: { icon: 'bell' },
  recordingrules: { icon: 'bell' },
  librarypanels: { icon: 'library-panel' },
  variables: { icon: 'brackets-curly' },
} as const satisfies Record<string, { icon: IconName }>;

export type UnsupportedKindKey = keyof typeof COUNTED_KINDS;

function isUnsupportedKindKey(key: string): key is UnsupportedKindKey {
  return key in COUNTED_KINDS;
}

const KIND_KEYS = Object.keys(COUNTED_KINDS).filter(isUnsupportedKindKey);

export interface UnsupportedKindCount {
  key: UnsupportedKindKey;
  count: number;
}

export interface UnsupportedCounts {
  total: number;
  byKind: UnsupportedKindCount[];
}

export const NO_UNSUPPORTED: UnsupportedCounts = { total: 0, byKind: [] };

export function unsupportedKindIcon(key: UnsupportedKindKey): IconName {
  return COUNTED_KINDS[key].icon;
}

/** "2 alert rules", "1 library panel" */
export function unsupportedKindLabel({ key, count }: UnsupportedKindCount): string {
  switch (key) {
    case 'alertrules':
      return t('provisioning.migrate.unsupported-alert-rules', '', {
        count,
        defaultValue_one: '{{count}} alert rule',
        defaultValue_other: '{{count}} alert rules',
      });
    case 'recordingrules':
      return t('provisioning.migrate.unsupported-recording-rules', '', {
        count,
        defaultValue_one: '{{count}} recording rule',
        defaultValue_other: '{{count}} recording rules',
      });
    case 'librarypanels':
      return t('provisioning.migrate.unsupported-library-panels', '', {
        count,
        defaultValue_one: '{{count}} library panel',
        defaultValue_other: '{{count}} library panels',
      });
    case 'variables':
      return t('provisioning.migrate.unsupported-variables', '', {
        count,
        defaultValue_one: '{{count}} variable',
        defaultValue_other: '{{count}} variables',
      });
  }
}

/**
 * The part of one folder's direct counts that the migration cannot move. A kind the registry offers
 * for migration on this instance (for example library panels, once the backend enables them) is
 * not unsupported, so the caller passes the plural resource names it does migrate.
 */
export function unsupportedFromCounts(
  parsedCounts: Record<string, number>,
  migratableResources: ReadonlySet<string>
): UnsupportedCounts {
  const byKind: UnsupportedKindCount[] = [];
  for (const key of KIND_KEYS) {
    const count = parsedCounts[key] ?? 0;
    if (count > 0 && !migratableResources.has(key)) {
      byKind.push({ key, count });
    }
  }
  return { total: byKind.reduce((sum, { count }) => sum + count, 0), byKind };
}

/**
 * Why a folder is flagged. A flagged folder can still be selected: the warning only says that the
 * migration leaves unsupported resources behind.
 * - `unsupported`: the folder, or a folder beneath it, holds unsupported resources.
 * - `parent`: the folder is clean itself, but a folder above it holds unsupported resources.
 *
 * Which resources they are is not part of the warning. A folder lists its own unsupported
 * resources next to its other resources, from `unsupportedResources` on its row.
 */
export type FolderWarning = 'unsupported' | 'parent';

/**
 * Names folders for a message, as a path from the top folder down ("Users / bob"), so two folders
 * with the same title can be told apart. A folder missing from `folders` is named by its uid.
 */
export function folderPathLabels(uids: string[], folders: Array<FolderRef & { title: string }>): string[] {
  const byUid = new Map(folders.map((folder) => [folder.uid, folder]));
  return uids.map((uid) => {
    const titles: string[] = [];
    // `seen` stops a malformed cyclic parent reference from looping forever.
    const seen = new Set<string>();
    let current = byUid.get(uid);
    while (current && !seen.has(current.uid)) {
      seen.add(current.uid);
      titles.unshift(current.title);
      current = current.parentUid ? byUid.get(current.parentUid) : undefined;
    }
    return titles.length > 0 ? titles.join(' / ') : uid;
  });
}

/** What a folder row carries once the unsupported-resource check has run. */
interface UnsupportedRowFields {
  warning?: FolderWarning;
  /** Unsupported resources directly in this folder. */
  unsupportedResources?: UnsupportedCounts;
}

/**
 * Puts each folder's warning and its own unsupported resources on its row, so both travel with the
 * folder. A row with neither is returned as it is, so rows that did not change keep their identity.
 */
export function attachUnsupported<T extends { uid: string }>(
  rows: T[],
  warnings: ReadonlyMap<string, FolderWarning>,
  directCounts: ReadonlyMap<string, UnsupportedCounts>
): Array<T & UnsupportedRowFields> {
  return rows.map((row) => {
    const warning = warnings.get(row.uid);
    const unsupportedResources = directCounts.get(row.uid);
    if (!warning && !unsupportedResources) {
      return row;
    }
    return { ...row, warning, unsupportedResources };
  });
}

/**
 * Works out which folders to warn about. `directCounts` holds each folder's own unsupported
 * resources, as `/counts` reports them (it does not include subfolders). Only flagged folders
 * appear in the result.
 *
 * Walks every folder, not only the ones the migrate tree shows: a subfolder that holds only
 * unsupported resources has no row, but it still flags the folders above it.
 */
export function computeWarnings(
  folders: FolderRef[],
  directCounts: ReadonlyMap<string, UnsupportedCounts>
): Map<string, FolderWarning> {
  const known = new Set(folders.map((folder) => folder.uid));
  const childrenOf = new Map<string, string[]>();
  const roots: string[] = [];
  for (const { uid, parentUid } of folders) {
    if (parentUid && parentUid !== uid && known.has(parentUid)) {
      const siblings = childrenOf.get(parentUid);
      if (siblings) {
        siblings.push(uid);
      } else {
        childrenOf.set(parentUid, [uid]);
      }
    } else {
      roots.push(uid);
    }
  }

  // Whether a folder, or any folder beneath it, holds unsupported resources.
  const subtreeHolds = new Map<string, boolean>();
  // `visiting` stops a malformed cyclic parent reference from recursing forever.
  const visiting = new Set<string>();
  const holds = (uid: string): boolean => {
    const cached = subtreeHolds.get(uid);
    if (cached !== undefined) {
      return cached;
    }
    if (visiting.has(uid)) {
      return false;
    }
    visiting.add(uid);
    let result = (directCounts.get(uid)?.total ?? 0) > 0;
    for (const child of childrenOf.get(uid) ?? []) {
      // Not short-circuited, so every folder beneath this one is worked out and cached too.
      result = holds(child) || result;
    }
    visiting.delete(uid);
    subtreeHolds.set(uid, result);
    return result;
  };

  const warnings = new Map<string, FolderWarning>();
  const visited = new Set<string>();
  const walk = (uid: string, ancestorHolds: boolean) => {
    if (visited.has(uid)) {
      return;
    }
    visited.add(uid);
    const holdsHere = holds(uid);
    if (holdsHere) {
      warnings.set(uid, 'unsupported');
    } else if (ancestorHolds) {
      warnings.set(uid, 'parent');
    }
    for (const child of childrenOf.get(uid) ?? []) {
      walk(child, ancestorHolds || holdsHere);
    }
  };
  roots.forEach((uid) => walk(uid, false));
  // Folders caught in a parent cycle are unreachable from any root; treat each as a root.
  known.forEach((uid) => walk(uid, false));
  return warnings;
}
