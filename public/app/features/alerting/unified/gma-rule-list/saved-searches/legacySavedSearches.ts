import { getDataSourceInstanceList } from '@grafana/runtime';
import { UserStorage } from '@grafana/runtime/internal';

import { logWarning } from '../../Analytics';
import { type SavedSearch } from '../../components/saved-searches/savedSearchesSchema';
import { validateSavedSearches } from '../../hooks/useGenericSavedSearches';
import { formatToken } from '../rule-search/setFilterValues';
import { type RawToken, tokenize } from '../rule-search/tokenizer';
import { type RuleKind } from '../shared/ruleKind';

import { savedSearchesStorageKey } from './useRuleListSavedSearches';

// The old rule list's single collection; it is read, never written.
const LEGACY_STORAGE_KEY = 'savedSearches';
const COPIED_MARKER_KEY = 'gmaRuleListSavedSearchesCopied';
const KINDS: RuleKind[] = ['alert', 'recording'];

/**
 * Copies the old rule list's saved searches into the Alert and Recording collections, once.
 * Throws when storage fails, leaving the marker unset so the next visit tries again; copies already made are skipped
 * by id, so a retry adds no duplicates. Once the marker is set, searches the user deletes or edits stay that way.
 */
export async function copyLegacySavedSearches(): Promise<void> {
  const storage = new UserStorage('alerting');
  if ((await storage.getItem(COPIED_MARKER_KEY)) === 'true') {
    return;
  }

  // getItem answers a failed read from browser storage, which would look like no searches at all and overwrite the
  // collection with the copies alone. updateItem reads fresh, throws on failure, and writes nothing when given back
  // undefined.
  let legacyRaw: string | null = null;
  await storage.updateItem(LEGACY_STORAGE_KEY, (raw) => {
    legacyRaw = raw;
    return undefined;
  });
  const legacy = parseSavedSearches(legacyRaw, LEGACY_STORAGE_KEY);
  const dataSourceUidsByName = new Map(
    (await getDataSourceInstanceList({ all: true })).map(({ name, uid }) => [name, uid])
  );

  for (const kind of KINDS) {
    const storageKey = savedSearchesStorageKey(kind);
    await storage.updateItem(storageKey, (raw) => {
      const destination = parseSavedSearches(raw, storageKey);
      const ids = new Set(destination.map(({ id }) => id));
      // A copied default stays the default only when the collection has none, so a default set on the new page wins.
      let hasDefault = destination.some(({ isDefault }) => isDefault);
      const copies: SavedSearch[] = [];
      for (const search of legacy) {
        if (legacyKind(search.query) !== kind || ids.has(search.id) || isDataSourceRulesOnly(search.query)) {
          continue;
        }
        const query = convertLegacyQuery(search.query, kind, dataSourceUidsByName);
        // Nothing left of it would filter, so it would list every rule under a name that says otherwise.
        if (query === '') {
          continue;
        }
        const isDefault = search.isDefault && !hasDefault;
        hasDefault = hasDefault || isDefault;
        copies.push({ ...search, query, isDefault });
      }
      return copies.length > 0 ? JSON.stringify([...destination, ...copies]) : undefined;
    });
  }
  await storage.setItem(COPIED_MARKER_KEY, 'true');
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

/** The old list has no GMA/DMA split: only `type:recording` goes to Recording rules. */
function legacyKind(query: string): RuleKind {
  return tokenize(query).some(({ key, value }) => key === 'type' && value === 'recording') ? 'recording' : 'alert';
}

/** `source:datasource` lists only data-source-managed rules, which the GMA pages never show. */
function isDataSourceRulesOnly(query: string): boolean {
  return tokenize(query).some(({ key, value }) => key === 'source' && value === 'datasource');
}

/** Throws on malformed JSON, so a collection that can't be read is never overwritten. */
function parseSavedSearches(raw: string | null, storageKey: string): SavedSearch[] {
  return raw === null ? [] : validateSavedSearches(JSON.parse(raw), storageKey);
}
