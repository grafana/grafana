import { store } from '@grafana/data';
import { getBackendSrv } from '@grafana/runtime';
import { FlagKeys, getFeatureFlagClient } from '@grafana/runtime/internal';
import { contextSrv } from 'app/core/services/context_srv';

import { ownedScopeResolved } from './analytics/main';
import { type OwnedScopeResolved } from './analytics/types';
import {
  createTtlCachedPromise,
  DeadlineError,
  listProbeCandidates,
  PROBE_TTL_MS,
  withDeadline,
} from './solutions/probeUtils';

const KNOWLEDGE_GRAPH_DATASOURCE_TYPE = 'grafana-knowledgegraph-datasource';

// The Cypher endpoint gives up after 2s, and the alerts list waits on this lookup.
const OWNED_SCOPE_TIMEOUT_MS = 2000;

// The endpoint rejects a LIMIT above the stack's row cap, which is 300 unless the stack raises it.
const MAX_OWNED_NAMESPACES = 300;

// The endpoint requires a time window and has no default; the last hour is what Knowledge Graph tooling defaults to.
const GRAPH_WINDOW_MS = 60 * 60 * 1000;

/**
 * POC only: an email to resolve ownership for instead of the signed-in user's, so someone who owns
 * nothing can preview another team's homepage. Set by hand in the browser's localStorage.
 */
export const OWNED_SCOPE_PREVIEW_EMAIL_STORAGE_KEY = 'grafana.home.ownedScope.previewEmail';

interface CypherResponse {
  rows?: unknown[][];
}

// One lookup, reported as it settles. Never rejects: a failed lookup owns nothing.
async function resolveOwnedNamespaces(): Promise<string[]> {
  const startedAt = Date.now();
  const settle = (state: OwnedScopeResolved['state'], namespaces: string[] = []): string[] => {
    // A count and a duration only: the names are customer data.
    ownedScopeResolved({ state, namespace_count: namespaces.length, duration_ms: Date.now() - startedAt });
    return namespaces;
  };

  try {
    const email: string = store.get(OWNED_SCOPE_PREVIEW_EMAIL_STORAGE_KEY) || contextSrv.user.email;
    const [datasource] = await listProbeCandidates(KNOWLEDGE_GRAPH_DATASOURCE_TYPE);
    if (!datasource || email === '') {
      return settle('unavailable');
    }

    // Namespaces owned by any team or group the user belongs to. Each identity source syncs its own
    // user node to the graph, and the email is the one property they share, in whatever casing the
    // source keeps: both sides are lower-cased. The endpoint takes no parameters, so the email goes
    // in as a JSON-escaped, double-quoted literal.
    const query =
      'MATCH (u:User)<-[:HAS_MEMBER]-(owner)-[:OWNS]->(ns:Namespace) ' +
      `WHERE toLower(u.email) = ${JSON.stringify(email.toLowerCase())} ` +
      `RETURN DISTINCT ns.name AS namespace ORDER BY namespace LIMIT ${MAX_OWNED_NAMESPACES}`;

    const response = await withDeadline(OWNED_SCOPE_TIMEOUT_MS, undefined, (signal) =>
      // The datasource's resource router, not /api/ds/query: it takes none of BackendSrv's data-request slots.
      getBackendSrv().post<CypherResponse>(
        `/api/datasources/uid/${encodeURIComponent(datasource.uid)}/resources/api-server/v1/query/cypher`,
        { query, start: startedAt - GRAPH_WINDOW_MS, end: startedAt },
        { showErrorAlert: false, abortSignal: signal }
      )
    );
    const namespaces = (response.rows ?? []).flatMap(([namespace]) =>
      typeof namespace === 'string' && namespace !== '' ? [namespace] : []
    );
    return settle(namespaces.length > 0 ? 'owned' : 'empty', namespaces);
  } catch (error) {
    return settle(error instanceof DeadlineError ? 'timeout' : 'error');
  }
}

const resolution = createTtlCachedPromise(resolveOwnedNamespaces, PROBE_TTL_MS);

/**
 * The Kubernetes namespaces the Knowledge Graph says the user's teams own, sorted. Every homepage
 * section shares one lookup per TTL window. Empty while the Knowledge Graph scope is off or the
 * lookup finds none, so each section keeps its own default. Never rejects.
 */
export function ownedNamespaces(): Promise<string[]> {
  const flags = getFeatureFlagClient();
  // Read per call, not cached: a value read before the flags loaded must not stick for a TTL window.
  const enabled =
    flags.getBooleanValue(FlagKeys.GrafanaHomepageKnowledgeGraphScope, false) &&
    // The graph is read through a legacy /api route, which a multi-tenant stack does not serve.
    !flags.getBooleanValue(FlagKeys.GrafanaMultiTenantHomepage, false) &&
    contextSrv.isSignedIn;
  return enabled ? resolution.get() : Promise.resolve([]);
}

// Reset the cached lookup (test seam).
export function resetOwnedScope(): void {
  resolution.reset();
}
