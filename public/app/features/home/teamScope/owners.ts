import { uniq, uniqBy } from 'lodash';

import { type DataSourceInstanceListItem } from '@grafana/data';
import { contextSrv } from 'app/core/services/context_srv';

import { queryGraph } from '../knowledgeGraph/knowledgeGraphApi';
import { createTtlCachedPromise, PROBE_TTL_MS, type TtlCachedPromise } from '../solutions/probeUtils';

// The endpoint rejects a LIMIT above the stack's row cap, which is 300 unless the stack raises it.
const MAX_OWNED_NAMESPACES = 300;

// Far more than the kinds of thing a team owns; the endpoint requires a LIMIT.
const MAX_OWNED_TYPES = 50;

// More teams and groups than anyone belongs to; the endpoint requires a LIMIT.
const MAX_TEAMS = 100;

// The default row cap: on a stack with more teams that own something, the last by name cannot be picked.
const MAX_OWNING_TEAMS = 300;

/**
 * Who the homepage is kept to, and what the Knowledge Graph says they own. Every homepage section
 * shares one run of a lookup per TTL window. A lookup rejects when the graph cannot answer it: the
 * section that asked decides what a failure shows.
 */
export interface Owners {
  /** The Knowledge Graph datasource that answers for them. */
  datasource: DataSourceInstanceListItem;
  /** The team the homepage is viewed as, by name; null for the teams of the signed-in user. */
  team: string | null;
  /** The Kubernetes namespaces they own, sorted. */
  namespaces(): Promise<string[]>;
  /**
   * The names they go by, in every form the graph holds: a Grafana team's title, a group's name
   * and its display name. A team viewed by name always goes by that name too.
   */
  teamNames(): Promise<string[]>;
  /** How many entities of each type they own, keyed by entity type. */
  entityCounts(): Promise<Record<string, number>>;
}

/**
 * The start of a query about some owners, matched as `owner`; `path` carries on from them, to what
 * they own. The endpoint takes no parameters, so a value goes in as a JSON-escaped, double-quoted
 * literal.
 */
type MatchOwners = (path?: string) => string;

// The teams and groups a user belongs to. Each identity source syncs its own user node to the
// graph, and the email is the one property they share, in whatever casing the source keeps: both
// sides are lower-cased.
function teamsOf(email: string): MatchOwners {
  const user = JSON.stringify(email.toLowerCase());
  return (path = '') => `MATCH (u:User)<-[:HAS_MEMBER]-(owner)${path} WHERE toLower(u.email) = ${user} `;
}

// One team, by name. The graph records ownership for groups, and naming their label keeps the
// read off every other node: without it the query takes most of the endpoint's time limit.
function oneTeam(name: string): MatchOwners {
  return (path = '') => `MATCH (owner:Group {name: ${JSON.stringify(name)}})${path} `;
}

async function ownedNamespaces(datasource: DataSourceInstanceListItem, owners: MatchOwners): Promise<string[]> {
  const rows = await queryGraph(
    datasource,
    owners('-[:OWNS]->(ns:Namespace)') +
      `RETURN DISTINCT ns.name AS namespace ORDER BY namespace LIMIT ${MAX_OWNED_NAMESPACES}`
  );
  return rows.flatMap(([namespace]) => (typeof namespace === 'string' && namespace !== '' ? [namespace] : []));
}

async function ownedEntityCounts(
  datasource: DataSourceInstanceListItem,
  owners: MatchOwners
): Promise<Record<string, number>> {
  const rows = await queryGraph(
    datasource,
    owners('-[:OWNS]->(owned)') +
      `RETURN labels(owned) AS type, count(DISTINCT owned) AS entities ORDER BY entities DESC LIMIT ${MAX_OWNED_TYPES}`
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
}

async function namesOf(datasource: DataSourceInstanceListItem, owners: MatchOwners): Promise<string[]> {
  const rows = await queryGraph(
    datasource,
    owners() +
      `RETURN DISTINCT owner.name AS name, owner.title AS title, owner.displayName AS displayName LIMIT ${MAX_TEAMS}`
  );
  // A Grafana team is named by its title; a group by its name and by its display name.
  return rows.flat().filter((name): name is string => typeof name === 'string' && name !== '');
}

function createOwners(datasource: DataSourceInstanceListItem, team: string | null): Owners {
  const { email } = contextSrv.user;
  if (team === null && email === '') {
    // The graph knows a user by their email: one without it belongs to none of its teams.
    return { datasource, team, namespaces: async () => [], teamNames: async () => [], entityCounts: async () => ({}) };
  }

  const owners = team === null ? teamsOf(email) : oneTeam(team);
  const namespaces = createTtlCachedPromise(() => ownedNamespaces(datasource, owners), PROBE_TTL_MS);
  const teamNames = createTtlCachedPromise(async () => {
    const names = await namesOf(datasource, owners);
    // A team viewed by name goes by it whatever the graph holds, so its labels match all the same.
    return uniq(team === null ? names : [team, ...names]);
  }, PROBE_TTL_MS);
  const entityCounts = createTtlCachedPromise(() => ownedEntityCounts(datasource, owners), PROBE_TTL_MS);

  // Queries go out in the order they are asked for. Asking for the namespaces first puts them ahead
  // of `lookup`: the alerts list waits on them.
  const behindNamespaces =
    <T>(lookup: TtlCachedPromise<T>) =>
    () => {
      namespaces.get().catch(() => undefined);
      return lookup.get();
    };

  return {
    datasource,
    team,
    namespaces: namespaces.get,
    teamNames: behindNamespaces(teamNames),
    entityCounts: behindNamespaces(entityCounts),
  };
}

const ownersByKey = new Map<string, Owners>();

/**
 * The owners of a homepage viewed as `team` on the stack `datasource` reads: that team, or for null
 * the teams of the signed-in user. One per team and datasource, so going back to a team within the
 * TTL window asks the graph nothing again.
 */
export function ownersFor(datasource: DataSourceInstanceListItem, team: string | null): Owners {
  const key = JSON.stringify([datasource.uid, team]);
  let owners = ownersByKey.get(key);
  if (!owners) {
    owners = createOwners(datasource, team);
    ownersByKey.set(key, owners);
  }
  return owners;
}

/** A team the homepage can be viewed as: a group the Knowledge Graph says owns something. */
export interface OwningTeam {
  /** What names the team in the graph, and the form a team label holds. */
  name: string;
  /** What the team is shown as, when that is not its name. */
  displayName?: string;
}

async function listOwningTeams(datasource: Pick<DataSourceInstanceListItem, 'uid'>): Promise<OwningTeam[]> {
  const rows = await queryGraph(
    datasource,
    'MATCH (owner:Group)-[:OWNS]->(owned) ' +
      `RETURN DISTINCT owner.name AS name, owner.displayName AS displayName ORDER BY name LIMIT ${MAX_OWNING_TEAMS}`
  );
  const teams = rows.flatMap(([name, displayName]): OwningTeam[] => {
    if (typeof name !== 'string' || name === '') {
      return [];
    }
    return [
      typeof displayName === 'string' && displayName !== '' && displayName !== name ? { name, displayName } : { name },
    ];
  });
  return uniqBy(teams, (team) => team.name);
}

const owningTeamsByDatasource = new Map<string, TtlCachedPromise<OwningTeam[]>>();

/**
 * The teams the homepage can be viewed as on the stack `datasource` reads, by name: every group
 * that owns something. Rejects when the graph cannot be read.
 */
export function owningTeams(datasource: Pick<DataSourceInstanceListItem, 'uid'>): Promise<OwningTeam[]> {
  let teams = owningTeamsByDatasource.get(datasource.uid);
  if (!teams) {
    teams = createTtlCachedPromise(() => listOwningTeams(datasource), PROBE_TTL_MS);
    owningTeamsByDatasource.set(datasource.uid, teams);
  }
  return teams.get();
}

// Reset the cached owners and lookups (test seam).
export function resetOwners(): void {
  ownersByKey.clear();
  owningTeamsByDatasource.clear();
}
