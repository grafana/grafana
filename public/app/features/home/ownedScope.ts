import { uniq } from 'lodash';

import { type DataSourceInstanceListItem, store } from '@grafana/data';
import { FlagKeys, getFeatureFlagClient } from '@grafana/runtime/internal';
import { contextSrv } from 'app/core/services/context_srv';

import { ownedScopeResolved } from './analytics/main';
import { type OwnedScopeResolved } from './analytics/types';
import { GRAPH_WINDOW_MS, knowledgeGraphDatasource, postToKnowledgeGraph } from './solutions/knowledgeGraphData';
import {
  createTtlCachedPromise,
  DeadlineError,
  PROBE_TTL_MS,
  type TtlCachedPromise,
  withDeadline,
} from './solutions/probeUtils';

// The Cypher endpoint gives up after 2s, and the alerts list waits on this lookup.
const OWNED_SCOPE_TIMEOUT_MS = 2000;

// The endpoint rejects a LIMIT above the stack's row cap, which is 300 unless the stack raises it.
const MAX_OWNED_NAMESPACES = 300;

// Far more than the kinds of thing a team owns; the endpoint requires a LIMIT.
const MAX_OWNED_TYPES = 50;

// More teams and groups than anyone belongs to; the endpoint requires a LIMIT.
const MAX_TEAMS = 100;

/**
 * POC only: an email to resolve ownership for instead of the signed-in user's, so someone who owns
 * nothing can preview another team's homepage. Set by hand in the browser's localStorage.
 */
export const OWNED_SCOPE_PREVIEW_EMAIL_STORAGE_KEY = 'grafana.home.ownedScope.previewEmail';

interface CypherResponse {
  rows?: unknown[][];
}

/** Runs tasks one at a time, in call order; a failed task does not hold up the next. */
function createSerialQueue(): <T>(task: () => Promise<T>) => Promise<T> {
  let tail: Promise<unknown> = Promise.resolve();
  return (task) => {
    const run = tail.then(task, task);
    tail = run.catch(() => undefined);
    return run;
  };
}

// The Cypher endpoint admits two queries per stack at a time and refuses a third, so the homepage
// sends its own one by one.
const oneAtATime = createSerialQueue();

// Rows of a read over the last hour up to `end`.
function queryGraph(
  datasource: Pick<DataSourceInstanceListItem, 'uid'>,
  query: string,
  end: number
): Promise<unknown[][]> {
  return oneAtATime(async () => {
    const response = await withDeadline(OWNED_SCOPE_TIMEOUT_MS, undefined, (signal) =>
      postToKnowledgeGraph<CypherResponse>(
        datasource,
        '/v1/query/cypher',
        { query, start: end - GRAPH_WINDOW_MS, end },
        signal
      )
    );
    return response.rows ?? [];
  });
}

// The email ownership is resolved for.
function ownerEmail(): string {
  return store.get(OWNED_SCOPE_PREVIEW_EMAIL_STORAGE_KEY) || contextSrv.user.email;
}

// The start of a query about the teams and groups the user belongs to, matched as `owner`; `path`
// carries on from them, to what they own. Each identity source syncs its own user node to the
// graph, and the email is the one property they share, in whatever casing the source keeps: both
// sides are lower-cased. The endpoint takes no parameters, so the email goes in as a
// JSON-escaped, double-quoted literal.
function fromOwners(email: string, path = ''): string {
  const user = JSON.stringify(email.toLowerCase());
  return `MATCH (u:User)<-[:HAS_MEMBER]-(owner)${path} WHERE toLower(u.email) = ${user} `;
}

/** What one lookup found, and how it settled. */
interface OwnedLookup {
  state: OwnedScopeResolved['state'];
  namespaces: string[];
}

// One lookup, reported as it settles. Never rejects: a failed lookup owns nothing.
async function resolveOwnedNamespaces(): Promise<OwnedLookup> {
  const startedAt = Date.now();
  const settle = (state: OwnedScopeResolved['state'], namespaces: string[] = []): OwnedLookup => {
    // A count and a duration only: the names are customer data.
    ownedScopeResolved({ state, namespace_count: namespaces.length, duration_ms: Date.now() - startedAt });
    return { state, namespaces };
  };

  try {
    const email = ownerEmail();
    const datasource = await knowledgeGraphDatasource();
    if (!datasource || email === '') {
      return settle('unavailable');
    }

    const rows = await queryGraph(
      datasource,
      fromOwners(email, '-[:OWNS]->(ns:Namespace)') +
        `RETURN DISTINCT ns.name AS namespace ORDER BY namespace LIMIT ${MAX_OWNED_NAMESPACES}`,
      startedAt
    );
    const namespaces = rows.flatMap(([namespace]) =>
      typeof namespace === 'string' && namespace !== '' ? [namespace] : []
    );
    return settle(namespaces.length > 0 ? 'owned' : 'empty', namespaces);
  } catch (error) {
    return settle(error instanceof DeadlineError ? 'timeout' : 'error');
  }
}

const resolution = createTtlCachedPromise(resolveOwnedNamespaces, PROBE_TTL_MS);

// Whether any namespace of the stack has an owner. Never rejects: a failed lookup finds none.
async function resolveOwnershipRecorded(): Promise<boolean> {
  try {
    const datasource = await knowledgeGraphDatasource();
    if (!datasource) {
      return false;
    }
    const rows = await queryGraph(
      datasource,
      'MATCH (owner)-[:OWNS]->(ns:Namespace) RETURN ns.name AS namespace LIMIT 1',
      Date.now()
    );
    return rows.length > 0;
  } catch {
    return false;
  }
}

const ownershipRecorded = createTtlCachedPromise(resolveOwnershipRecorded, PROBE_TTL_MS);

// Entities the user's teams own, counted by type. Never rejects: a failed lookup owns nothing.
async function resolveOwnedEntityCounts(): Promise<Record<string, number>> {
  try {
    const email = ownerEmail();
    const datasource = await knowledgeGraphDatasource();
    if (!datasource || email === '') {
      return {};
    }
    const rows = await queryGraph(
      datasource,
      fromOwners(email, '-[:OWNS]->(owned)') +
        `RETURN labels(owned) AS type, count(DISTINCT owned) AS entities ORDER BY entities DESC LIMIT ${MAX_OWNED_TYPES}`,
      Date.now()
    );
    const counts: Record<string, number> = {};
    for (const [labels, entities] of rows) {
      // The graph returns a node's labels as a list; its type is the first.
      const type: unknown = Array.isArray(labels) ? labels[0] : labels;
      if (typeof type === 'string' && typeof entities === 'number') {
        counts[type] = (counts[type] ?? 0) + entities;
      }
    }
    return counts;
  } catch {
    return {};
  }
}

const entityCounts = createTtlCachedPromise(resolveOwnedEntityCounts, PROBE_TTL_MS);

// The names of the teams and groups the user belongs to. Never rejects: a failed lookup finds none.
async function resolveTeamNames(): Promise<string[]> {
  try {
    const email = ownerEmail();
    const datasource = await knowledgeGraphDatasource();
    if (!datasource || email === '') {
      return [];
    }
    const rows = await queryGraph(
      datasource,
      fromOwners(email) +
        `RETURN DISTINCT owner.name AS name, owner.title AS title, owner.displayName AS displayName LIMIT ${MAX_TEAMS}`,
      Date.now()
    );
    // A Grafana team is named by its title; a group by its name and by its display name.
    return uniq(rows.flat().filter((name): name is string => typeof name === 'string' && name !== ''));
  } catch {
    return [];
  }
}

const teamNames = createTtlCachedPromise(resolveTeamNames, PROBE_TTL_MS);

// Runs a lookup behind the namespaces one in the queue: the alerts list waits on that one.
function afterNamespaces<T>(lookup: TtlCachedPromise<T>): Promise<T> {
  return resolution.get().then(() => lookup.get());
}

function scopeEnabled(): boolean {
  const flags = getFeatureFlagClient();
  // Read per call, not cached: a value read before the flags loaded must not stick for a TTL window.
  return (
    flags.getBooleanValue(FlagKeys.GrafanaHomepageKnowledgeGraphScope, false) &&
    // The Knowledge Graph datasource does not serve multi-tenant stacks yet.
    !flags.getBooleanValue(FlagKeys.GrafanaMultiTenantHomepage, false) &&
    contextSrv.isSignedIn
  );
}

/**
 * The Kubernetes namespaces the Knowledge Graph says the user's teams own, sorted. Every homepage
 * section shares one lookup per TTL window. Empty while the Knowledge Graph scope is off or the
 * lookup finds none, so each section keeps its own default. Never rejects.
 */
export function ownedNamespaces(): Promise<string[]> {
  return scopeEnabled() ? resolution.get().then(({ namespaces }) => namespaces) : Promise.resolve([]);
}

/**
 * True only when the graph positively says the user's teams own no namespace: it answered, the
 * stack records who owns its namespaces, and none is theirs. False whenever it cannot tell, so no
 * section hides anything on a guess. Never rejects.
 */
export async function ownsNoNamespace(): Promise<boolean> {
  if (!scopeEnabled()) {
    return false;
  }
  const { state } = await resolution.get();
  // On a stack where nobody owns a namespace, owning none says nothing about this user.
  return state === 'empty' && ownershipRecorded.get();
}

/**
 * How many entities of each type the Knowledge Graph says the user's teams own, keyed by entity
 * type. Empty while the Knowledge Graph scope is off or the lookup finds none. Never rejects.
 */
export function ownedEntityCounts(): Promise<Record<string, number>> {
  return scopeEnabled() ? afterNamespaces(entityCounts) : Promise.resolve({});
}

/**
 * The names of the teams and groups the Knowledge Graph says the user belongs to, in every form
 * it holds: a Grafana team's title, a group's name and its display name. Empty while the
 * Knowledge Graph scope is off or the lookup finds none. Never rejects.
 */
export function ownTeamNames(): Promise<string[]> {
  return scopeEnabled() ? afterNamespaces(teamNames) : Promise.resolve([]);
}

// Reset the cached lookups (test seam).
export function resetOwnedScope(): void {
  resolution.reset();
  ownershipRecorded.reset();
  entityCounts.reset();
  teamNames.reset();
}
