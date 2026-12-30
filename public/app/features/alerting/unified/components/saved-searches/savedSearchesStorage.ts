import { UserStorage } from '@grafana/runtime/internal';

import { logError, logWarning } from '../../Analytics';
import { type SavedSearchesConfig } from '../../hooks/useGenericSavedSearches';

import { type SavedSearch, savedSearchSchema, savedSearchesArraySchema } from './savedSearchesSchema';

/**
 * Unlike `createStorageLoader`, throws when storage fails instead of answering with no searches, so a caller never
 * mistakes a failed read for an empty collection.
 */
export async function readSavedSearches(config: SavedSearchesConfig): Promise<SavedSearch[]> {
  const raw = await readFreshItem(getAlertingStorage(), config.storageKey);
  return parseSavedSearches(raw, config.storageKey);
}

/**
 * What `getItem` answers after loading the record fresh: the server value, or browser storage while the server has
 * no record. Throws when the load fails, where `getItem` would answer from a stale cache or browser storage.
 */
export async function readFreshItem(storage: UserStorage, key: string): Promise<string | null> {
  // With `undefined`, `updateItem` only loads the record and refreshes the cache that `getItem` reads.
  await storage.updateItem(key, () => undefined);
  return storage.getItem(key);
}

/** Merges with what is stored right now, skipping ids already stored. Throws when storage fails. */
export async function addSavedSearches(config: SavedSearchesConfig, searches: SavedSearch[]): Promise<void> {
  await getAlertingStorage().updateItem(config.storageKey, (raw) => {
    const stored = parseSavedSearches(raw, config.storageKey);
    const storedIds = new Set(stored.map(({ id }) => id));
    const added = searches.filter(({ id }) => !storedIds.has(id));
    // Stored searches come first, so a stored default wins over an added one.
    return added.length > 0 ? JSON.stringify(keepFirstDefaultOnly([...stored, ...added])) : undefined;
  });
}

// Not built at module load: `UserStorage` reads the signed-in user when it's constructed. Instances share one cache.
export function getAlertingStorage(): UserStorage {
  return new UserStorage('alerting');
}

/** A value that isn't JSON is logged and read as no searches, as nothing can ever read it. */
export function parseSavedSearches(raw: string | null, storageKey: string): SavedSearch[] {
  if (!raw) {
    return [];
  }
  try {
    return validateSavedSearches(JSON.parse(raw), storageKey);
  } catch (error) {
    logError(error instanceof Error ? error : new Error('Failed to parse saved searches JSON'), {
      context: `parseSavedSearches(${storageKey})`,
    });
    return [];
  }
}

function keepFirstDefaultOnly(searches: SavedSearch[]): SavedSearch[] {
  const firstDefault = searches.find(({ isDefault }) => isDefault);
  return searches.map((search) => ({ ...search, isDefault: search === firstDefault }));
}

/**
 * Validates and parses an array of saved searches using zod schema.
 * Returns valid entries and logs warnings for invalid data.
 */
function validateSavedSearches(data: unknown, storageKey: string): SavedSearch[] {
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
