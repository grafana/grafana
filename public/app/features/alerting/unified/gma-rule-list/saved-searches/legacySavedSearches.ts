import { getDataSourceInstanceList } from '@grafana/runtime';
import { UserStorage } from '@grafana/runtime/internal';

import { logWarning } from '../../Analytics';
import { type SavedSearch } from '../../components/saved-searches/savedSearchesSchema';
import { createStorageLoader } from '../../hooks/useGenericSavedSearches';
import { formatToken } from '../rule-search/setFilterValues';
import { type RawToken, tokenize } from '../rule-search/tokenizer';
import { type RuleKind } from '../shared/ruleKind';

import { savedSearchesStorageKey } from './useRuleListSavedSearches';

// The old rule list's single collection; it is read, never written.
const LEGACY_STORAGE_KEY = 'savedSearches';
const KINDS: RuleKind[] = ['alert', 'recording'];

/**
 * Copies the old rule list's saved searches into the Alert and Recording collections, once per kind.
 * A kind's marker is set only after its collection is written, so a failed write is retried on the next visit;
 * ids already in the collection are skipped, so a retry adds no duplicates. Once the marker is set, searches the
 * user deletes or edits stay that way.
 */
export async function copyLegacySavedSearches(): Promise<void> {
  const storage = new UserStorage('alerting');
  const pending: RuleKind[] = [];
  for (const kind of KINDS) {
    if ((await storage.getItem(markerKey(kind))) !== 'true') {
      pending.push(kind);
    }
  }
  if (pending.length === 0) {
    return;
  }

  const legacy = await createStorageLoader({ storageKey: LEGACY_STORAGE_KEY })();
  const dataSourceUidsByName =
    legacy.length > 0
      ? new Map((await getDataSourceInstanceList({ all: true })).map(({ name, uid }) => [name, uid]))
      : new Map();

  for (const kind of pending) {
    try {
      const storageKey = savedSearchesStorageKey(kind);
      const destination = await createStorageLoader({ storageKey })();
      const copies = legacy.filter((search) => legacyKind(search.query) === kind);
      const merged = mergeCopies(destination, copies, (query) => convertLegacyQuery(query, kind, dataSourceUidsByName));
      if (merged.length > destination.length) {
        await storage.setItem(storageKey, JSON.stringify(merged));
      }
      await storage.setItem(markerKey(kind), 'true');
    } catch (error) {
      logWarning('Failed to copy the old rule list saved searches', { kind });
    }
  }
}

/** Rewrites an old rule list query in the GMA rule list syntax. Unknown data-source names stay as typed. */
export function convertLegacyQuery(query: string, kind: RuleKind, dataSourceUidsByName: Map<string, string>): string {
  const dropped = new Set<string>();

  const tokens = tokenize(query).flatMap((token): RawToken[] => {
    const { key, value } = token;
    if (key === null) {
      return [token];
    }
    // Kept, these would read as rule title text on the new pages.
    if (DROPPED_KEYS.has(key) || (kind === 'recording' && ALERT_ONLY_KEYS.has(key))) {
      dropped.add(key);
      return [];
    }
    if (key === 'namespace') {
      return [{ ...token, key: 'folder' }];
    }
    if (key === 'datasource') {
      return [{ ...token, value: dataSourceUidsByName.get(value) ?? value }];
    }
    return [{ ...token, value: RENAMED_VALUES[key]?.[value] ?? value }];
  });

  if (dropped.size > 0) {
    logWarning('Removed filters from a copied saved search', { keys: [...dropped].sort().join(',') });
  }
  return tokens.map(formatToken).join(' ');
}

const DROPPED_KEYS = new Set(['group', 'type', 'source']);
const ALERT_ONLY_KEYS = new Set(['state', 'dashboard', 'contactPoint', 'policy']);
// The old list saves `state:normal` as `state:inactive`.
const RENAMED_VALUES: Record<string, Record<string, string>> = {
  state: { inactive: 'normal' },
  health: { err: 'error' },
};

function markerKey(kind: RuleKind): string {
  return `${savedSearchesStorageKey(kind)}Migrated`;
}

/** The old list has no GMA/DMA split: only `type:recording` goes to Recording rules. */
function legacyKind(query: string): RuleKind {
  return tokenize(query).some(({ key, value }) => key === 'type' && value === 'recording') ? 'recording' : 'alert';
}

/** A copied default stays the default only when the collection has none, so a default set on the new page wins. */
function mergeCopies(
  destination: SavedSearch[],
  copies: SavedSearch[],
  convert: (query: string) => string
): SavedSearch[] {
  const ids = new Set(destination.map(({ id }) => id));
  let hasDefault = destination.some(({ isDefault }) => isDefault);
  const added: SavedSearch[] = [];
  for (const search of copies) {
    if (ids.has(search.id)) {
      continue;
    }
    const isDefault = search.isDefault && !hasDefault;
    hasDefault = hasDefault || isDefault;
    added.push({ ...search, query: convert(search.query), isDefault });
  }
  return [...destination, ...added];
}
