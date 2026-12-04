import { UserStorage } from '@grafana/runtime/internal';

import { logWarning } from '../../Analytics';
import { type SavedSearchesConfig } from '../../hooks/useGenericSavedSearches';

import { type SavedSearch, savedSearchSchema, savedSearchesArraySchema } from './savedSearchesSchema';

/**
 * Unlike `createStorageLoader`, throws when storage fails or holds malformed JSON instead of answering with no
 * searches, so a caller never mistakes a failed read for an empty collection.
 */
export async function readSavedSearches(config: SavedSearchesConfig): Promise<SavedSearch[]> {
  let raw: string | null = null;
  // `getItem` answers a failed read from browser storage; `updateItem` reads fresh and writes nothing for undefined.
  await getUserStorage(config).updateItem(config.storageKey, (current) => {
    raw = current;
    return undefined;
  });
  return parseSavedSearches(raw, config.storageKey);
}

/** Merges with what is stored right now, skipping ids already stored. Throws when storage fails. */
export async function addSavedSearches(config: SavedSearchesConfig, searches: SavedSearch[]): Promise<void> {
  await getUserStorage(config).updateItem(config.storageKey, (raw) => {
    const stored = parseSavedSearches(raw, config.storageKey);
    const storedIds = new Set(stored.map(({ id }) => id));
    const added = searches.filter(({ id }) => !storedIds.has(id));
    // Stored searches come first, so a stored default wins over an added one.
    return added.length > 0 ? JSON.stringify(keepFirstDefaultOnly([...stored, ...added])) : undefined;
  });
}

function getUserStorage(config: SavedSearchesConfig): UserStorage {
  return new UserStorage(config.serviceNamespace || 'alerting');
}

function parseSavedSearches(raw: string | null, storageKey: string): SavedSearch[] {
  return raw === null ? [] : validateSavedSearches(JSON.parse(raw), storageKey);
}

function keepFirstDefaultOnly(searches: SavedSearch[]): SavedSearch[] {
  const firstDefault = searches.find(({ isDefault }) => isDefault);
  return searches.map((search) => ({ ...search, isDefault: search === firstDefault }));
}

/**
 * Validates and parses an array of saved searches using zod schema.
 * Returns valid entries and logs warnings for invalid data.
 */
export function validateSavedSearches(data: unknown, storageKey: string): SavedSearch[] {
  const result = savedSearchesArraySchema.safeParse(data);

  if (result.success) {
    return result.data;
  }

  // If the whole array failed, try to salvage individual valid entries
  if (!Array.isArray(data)) {
    logWarning(`Saved searches data for ${storageKey} is not an array, returning empty array`);
    return [];
  }

  logWarning(`Saved searches validation failed for ${storageKey}, filtering invalid entries`, {
    issues: JSON.stringify(result.error.issues),
  });

  const validEntries: SavedSearch[] = [];
  for (const item of data) {
    const itemResult = savedSearchSchema.safeParse(item);
    if (itemResult.success) {
      validEntries.push(itemResult.data);
    }
  }
  return validEntries;
}
