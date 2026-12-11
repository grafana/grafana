import { store } from '@grafana/data';

export const PINNED_SERVICE_STORAGE_KEY = 'grafana.drilldown.home.pinnedService';

/** Enough to find the same entity again: a name alone can repeat across environments, sites and namespaces. */
export interface PinnedService {
  name: string;
  env?: string;
  site?: string;
  namespace?: string;
}

function optionalString(value: unknown): string | undefined {
  return typeof value === 'string' && value !== '' ? value : undefined;
}

/** The last service the user searched for, or undefined when nothing valid is stored. */
export function getPinnedService(): PinnedService | undefined {
  const raw = store.get(PINNED_SERVICE_STORAGE_KEY);
  if (typeof raw !== 'string') {
    return undefined;
  }

  let parsed: unknown;
  try {
    parsed = JSON.parse(raw);
  } catch {
    return undefined;
  }

  if (typeof parsed !== 'object' || parsed === null || !('name' in parsed)) {
    return undefined;
  }
  const name = optionalString(parsed.name);
  if (!name) {
    return undefined;
  }

  return {
    name,
    env: 'env' in parsed ? optionalString(parsed.env) : undefined,
    site: 'site' in parsed ? optionalString(parsed.site) : undefined,
    namespace: 'namespace' in parsed ? optionalString(parsed.namespace) : undefined,
  };
}

/** Best effort: a full or unavailable storage drops the pin rather than breaking the page. */
export function setPinnedService({ name, env, site, namespace }: PinnedService): void {
  store.set(PINNED_SERVICE_STORAGE_KEY, JSON.stringify({ name, env, site, namespace }));
}

export function clearPinnedService(): void {
  store.delete(PINNED_SERVICE_STORAGE_KEY);
}
