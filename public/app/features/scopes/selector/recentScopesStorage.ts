import { type Scope, type Store } from '@grafana/data';
import { config } from '@grafana/runtime';
import { contextSrv } from 'app/core/services/context_srv';

const RECENT_SCOPES_KEY_PREFIX = 'grafana.scopes.recent';
export const RECENT_SCOPES_CHANGED_EVENT = 'grafana.scopes.recent-changed';
export const RECENT_SCOPES_MAX = 4;

export interface StoredRecentScopeSet {
  scopeIds: string[];
  scopeNodeId?: string;
  version: string;
}

function toStorageId(value: number | undefined): number {
  return typeof value === 'number' && Number.isFinite(value) ? value : 0;
}

// localStorage survives logout and org switches, so each user and org gets its own key.
export function getRecentScopesKey(): string {
  const orgId = toStorageId(contextSrv.user?.orgId);
  const userId = toStorageId(contextSrv.user?.id);
  return `${RECENT_SCOPES_KEY_PREFIX}.${orgId}.${userId}`;
}

function clearLegacyRecentScopesKey(store: Store): void {
  try {
    store.delete(RECENT_SCOPES_KEY_PREFIX);
  } catch {
    // Storage unavailable (e.g. SecurityError in sandboxed iframes)
  }
}

export function readStoredRecentScopes(store: Store): StoredRecentScopeSet[] {
  clearLegacyRecentScopesKey(store);

  let parsed: unknown;
  try {
    const content = store.get(getRecentScopesKey());
    parsed = JSON.parse(content || '[]');
  } catch {
    return [];
  }

  if (!Array.isArray(parsed)) {
    return [];
  }

  const currentVersion = config.buildInfo.version;
  const result: StoredRecentScopeSet[] = [];

  for (const entry of parsed) {
    if (
      typeof entry !== 'object' ||
      entry === null ||
      !Array.isArray(entry.scopeIds) ||
      !entry.scopeIds.every((id: unknown) => typeof id === 'string') ||
      entry.scopeIds.length === 0
    ) {
      continue;
    }

    const cleaned: StoredRecentScopeSet = { scopeIds: entry.scopeIds, version: entry.version ?? '' };

    // Strip stale scopeNodeId if version doesn't match current build
    if (entry.scopeNodeId && entry.version === currentVersion) {
      cleaned.scopeNodeId = entry.scopeNodeId;
    }

    result.push(cleaned);
  }

  return result;
}

export function writeRecentScope(store: Store, scopes: Scope[], scopeNodeId?: string): void {
  if (scopes.length === 0) {
    return;
  }

  const scopeIds = scopes.map((s) => s.metadata.name);
  const hasDefaultPath = (scopes[0]?.spec.defaultPath?.length ?? 0) > 0;
  const version = config.buildInfo.version;

  const entry: StoredRecentScopeSet = { scopeIds, version };
  // Only store scopeNodeId when the scope lacks a defaultPath (it's the fallback navigation method)
  if (!hasDefaultPath && scopeNodeId) {
    entry.scopeNodeId = scopeNodeId;
  }

  const fingerprint = [...scopeIds].sort().join(',');
  const current = readStoredRecentScopes(store).filter((e) => [...e.scopeIds].sort().join(',') !== fingerprint);
  const updated = [entry, ...current].slice(0, RECENT_SCOPES_MAX);
  const key = getRecentScopesKey();

  try {
    store.set(key, JSON.stringify(updated), { throwOnFailure: true });
  } catch (e) {
    if (e instanceof DOMException && e.name === 'QuotaExceededError' && updated.length > 1) {
      // Retry once with the oldest entry dropped to reclaim space
      try {
        store.set(key, JSON.stringify(updated.slice(0, -1)), { throwOnFailure: true });
      } catch {
        return;
      }
    } else {
      // Storage unavailable (e.g. SecurityError in sandboxed iframes) — silently skip
      return;
    }
  }
  // Dispatch outside the try so a throwing event listener isn't silently swallowed
  window.dispatchEvent(new Event(RECENT_SCOPES_CHANGED_EVENT));
}
