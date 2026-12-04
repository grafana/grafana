import { uniq, uniqBy } from 'lodash';

import { type DataSourceInstanceListItem } from '@grafana/data';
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

// The default row cap: on a stack with more teams that own something, the last by name cannot be picked.
const MAX_OWNER_TEAMS = 300;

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

/**
 * The start of a query about the owners a lookup is for, matched as `owner`; `path` carries on
 * from them, to what they own. The endpoint takes no parameters, so a value goes in as a
 * JSON-escaped, double-quoted literal.
 */
type FromOwners = (path?: string) => string;

// The teams and groups the user belongs to. Each identity source syncs its own user node to the
// graph, and the email is the one property they share, in whatever casing the source keeps: both
// sides are lower-cased.
function fromTeamsOf(email: string): FromOwners {
  const user = JSON.stringify(email.toLowerCase());
  return (path = '') => `MATCH (u:User)<-[:HAS_MEMBER]-(owner)${path} WHERE toLower(u.email) = ${user} `;
}

// One team, by name. The graph records ownership for groups, and naming their label keeps the
// read off every other node: without it the query takes most of the endpoint's time limit.
function fromTeam(name: string): FromOwners {
  return (path = '') => `MATCH (owner:Group {name: ${JSON.stringify(name)}})${path} `;
}

// The owners a lookup for `team` is about: that team, or for '' the teams of the signed-in user.
// Null when there is nobody to ask about.
function ownersFor(team: string): FromOwners | null {
  if (team !== '') {
    return fromTeam(team);
  }
  const { email } = contextSrv.user;
  return email === '' ? null : fromTeamsOf(email);
}

/** What one lookup found, and how it settled. */
interface OwnedLookup {
  state: OwnedScopeResolved['state'];
  namespaces: string[];
}

// One lookup, reported as it settles. Never rejects: a failed lookup owns nothing.
async function resolveOwnedNamespaces(team: string): Promise<OwnedLookup> {
  const startedAt = Date.now();
  const settle = (state: OwnedScopeResolved['state'], namespaces: string[] = []): OwnedLookup => {
    // A count and a duration only: the names are customer data.
    ownedScopeResolved({ state, namespace_count: namespaces.length, duration_ms: Date.now() - startedAt });
    return { state, namespaces };
  };

  try {
    const owners = ownersFor(team);
    const datasource = await knowledgeGraphDatasource();
    if (!datasource || !owners) {
      return settle('unavailable');
    }

    const rows = await queryGraph(
      datasource,
      owners('-[:OWNS]->(ns:Namespace)') +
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

// Entities the owners own, counted by type. Never rejects: a failed lookup owns nothing.
async function resolveOwnedEntityCounts(team: string): Promise<Record<string, number>> {
  try {
    const owners = ownersFor(team);
    const datasource = await knowledgeGraphDatasource();
    if (!datasource || !owners) {
      return {};
    }
    const rows = await queryGraph(
      datasource,
      owners('-[:OWNS]->(owned)') +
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

// The names the owners go by. Never rejects: a failed lookup finds only the name it was given.
async function resolveTeamNames(team: string): Promise<string[]> {
  // A team viewed by name goes by it whatever the graph holds, so its labels match all the same.
  const given = team === '' ? [] : [team];
  try {
    const owners = ownersFor(team);
    const datasource = await knowledgeGraphDatasource();
    if (!datasource || !owners) {
      return given;
    }
    const rows = await queryGraph(
      datasource,
      owners() +
        `RETURN DISTINCT owner.name AS name, owner.title AS title, owner.displayName AS displayName LIMIT ${MAX_TEAMS}`,
      Date.now()
    );
    // A Grafana team is named by its title; a group by its name and by its display name.
    const held = rows.flat().filter((name): name is string => typeof name === 'string' && name !== '');
    return uniq([...given, ...held]);
  } catch {
    return given;
  }
}

/** The lookups about one set of owners. */
interface OwnerLookups {
  namespaces: TtlCachedPromise<OwnedLookup>;
  entityCounts: TtlCachedPromise<Record<string, number>>;
  teamNames: TtlCachedPromise<string[]>;
}

// One set per team the homepage was viewed as, under '' the user's own teams: going back to a
// team within the TTL window asks the graph nothing again.
const lookupsByTeam = new Map<string, OwnerLookups>();

function lookupsFor(team: string): OwnerLookups {
  let lookups = lookupsByTeam.get(team);
  if (!lookups) {
    lookups = {
      namespaces: createTtlCachedPromise(() => resolveOwnedNamespaces(team), PROBE_TTL_MS),
      entityCounts: createTtlCachedPromise(() => resolveOwnedEntityCounts(team), PROBE_TTL_MS),
      teamNames: createTtlCachedPromise(() => resolveTeamNames(team), PROBE_TTL_MS),
    };
    lookupsByTeam.set(team, lookups);
  }
  return lookups;
}

// Runs a lookup behind the namespaces one in the queue: the alerts list waits on that one.
function afterNamespaces<T>(lookups: OwnerLookups, pick: (lookups: OwnerLookups) => TtlCachedPromise<T>): Promise<T> {
  return lookups.namespaces.get().then(() => pick(lookups).get());
}

/** A team the homepage can be viewed as: a group the Knowledge Graph says owns something. */
export interface OwnerTeam {
  /** What names the team in the graph, and the form a team label holds. */
  name: string;
  /** What the team is shown as, when that is not its name. */
  displayName?: string;
}

// Every group that owns something, by name. Rejects when the graph cannot be read.
async function resolveOwnerTeams(): Promise<OwnerTeam[]> {
  const datasource = await knowledgeGraphDatasource();
  if (!datasource) {
    return [];
  }
  const rows = await queryGraph(
    datasource,
    'MATCH (owner:Group)-[:OWNS]->(owned) ' +
      `RETURN DISTINCT owner.name AS name, owner.displayName AS displayName ORDER BY name LIMIT ${MAX_OWNER_TEAMS}`,
    Date.now()
  );
  const teams = rows.flatMap(([name, displayName]): OwnerTeam[] => {
    if (typeof name !== 'string' || name === '') {
      return [];
    }
    return [
      typeof displayName === 'string' && displayName !== '' && displayName !== name ? { name, displayName } : { name },
    ];
  });
  return uniqBy(teams, (team) => team.name);
}

const ownerTeamList = createTtlCachedPromise(resolveOwnerTeams, PROBE_TTL_MS);

/** Whether the homepage scopes itself with the Knowledge Graph for the signed-in user. */
export function knowledgeGraphScopeEnabled(): boolean {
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
 * The Kubernetes namespaces the Knowledge Graph says the owners own, sorted. The owners are
 * `team`, the team the homepage is viewed as, or for '' the teams of the signed-in user: the same
 * goes for every lookup here. Every homepage section shares one lookup per team and TTL window.
 * Empty while the Knowledge Graph scope is off or the lookup finds none, so each section keeps
 * its own default. Never rejects.
 */
export function ownedNamespaces(team = ''): Promise<string[]> {
  return knowledgeGraphScopeEnabled()
    ? lookupsFor(team)
        .namespaces.get()
        .then(({ namespaces }) => namespaces)
    : Promise.resolve([]);
}

/**
 * True only when the graph positively says the owners own no namespace: it answered, the stack
 * records who owns its namespaces, and none is theirs. False whenever it cannot tell, so no
 * section hides anything on a guess. Never rejects.
 */
export async function ownsNoNamespace(team = ''): Promise<boolean> {
  if (!knowledgeGraphScopeEnabled()) {
    return false;
  }
  const { state } = await lookupsFor(team).namespaces.get();
  // On a stack where nobody owns a namespace, owning none says nothing about these owners.
  return state === 'empty' && ownershipRecorded.get();
}

/**
 * How many entities of each type the Knowledge Graph says the owners own, keyed by entity type.
 * Empty while the Knowledge Graph scope is off or the lookup finds none. Never rejects.
 */
export function ownedEntityCounts(team = ''): Promise<Record<string, number>> {
  return knowledgeGraphScopeEnabled()
    ? afterNamespaces(lookupsFor(team), (lookups) => lookups.entityCounts)
    : Promise.resolve({});
}

/**
 * The names the owners go by, in every form the Knowledge Graph holds: a Grafana team's title, a
 * group's name and its display name. A team viewed by name always goes by that name too. Empty
 * while the Knowledge Graph scope is off, or when the lookup for the user's teams finds none.
 * Never rejects.
 */
export function ownTeamNames(team = ''): Promise<string[]> {
  return knowledgeGraphScopeEnabled()
    ? afterNamespaces(lookupsFor(team), (lookups) => lookups.teamNames)
    : Promise.resolve([]);
}

/**
 * The teams the homepage can be viewed as, by name. Empty while the Knowledge Graph scope is off
 * or the stack has no Knowledge Graph. Rejects when the graph cannot be read.
 */
export function ownerTeams(): Promise<OwnerTeam[]> {
  return knowledgeGraphScopeEnabled() ? ownerTeamList.get() : Promise.resolve([]);
}

// Reset the cached lookups (test seam).
export function resetOwnedScope(): void {
  lookupsByTeam.clear();
  ownershipRecorded.reset();
  ownerTeamList.reset();
}
