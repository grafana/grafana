import { memoize } from 'micro-memoize';
import { useMemo } from 'react';

import {
  type DataSourceInstanceListItem,
  formattedValueToString,
  getValueFormat,
  type IconName,
  locationUtil,
} from '@grafana/data';
import { t } from '@grafana/i18n';
import {
  useFlagGrafanaHomepageKnowledgeGraphScope,
  useFlagGrafanaMultiTenantHomepage,
} from '@grafana/runtime/internal';
import {
  APP_OBSERVABILITY_APP_ID,
  DATABASE_OBSERVABILITY_APP_ID,
  SERVICECENTER_APP_ID,
  SLO_APP_ID,
} from 'app/core/appPluginIds';

import { ownedEntityCounts, ownedNamespaces, ownTeamNames } from '../ownedScope';
import { teamLabelRegex, tolerantTeamsPattern } from '../teamLabel';
import { useViewedTeam } from '../useViewedTeam';

import { type EntityCount, type EntityCounts, fetchEntityCounts, knowledgeGraphDatasource } from './knowledgeGraphData';
import { accessibleAppPage, openAppLabel } from './pluginPages';
import { type KnowledgeGraphCardId, type Solution, type SolutionCta } from './types';

const formatCount = getValueFormat('short');
const formatted = (count: number) => formattedValueToString(formatCount(count));

/**
 * What traces an entity to the owners: its namespace is one they own, or its team label names one
 * of them.
 */
type Ownership = 'namespace' | 'team';

// The entity property each kind of ownership reads; the count is split by it.
const OWNERSHIP_PROPERTY: Record<Ownership, string> = { namespace: 'namespace', team: 'team_name' };

/** Tells whether a group of a split count is the owners' own. */
type OwnGroup = (group: string) => boolean;

/**
 * A card the Knowledge Graph fills in with the entities of `entityType` that trace to the owners.
 * Whether it shows, its count and its health come from the graph; this holds only what the graph
 * does not.
 */
interface KnowledgeGraphCard {
  id: KnowledgeGraphCardId;
  entityType: string;
  title: string;
  icon: IconName;
  /** The app the card opens. */
  appId: string;
  /** What traces the type's entities to their owners. */
  ownedThrough: Ownership;
  countLabel: (count: number, value: string) => string;
}

// Built per call: t() needs the loaded locale.
function knowledgeGraphCards(): KnowledgeGraphCard[] {
  return [
    {
      id: 'slo',
      entityType: 'Slo',
      title: t('home.solutions.slo.title', 'SLO'),
      icon: 'tachometer-fast',
      appId: SLO_APP_ID,
      ownedThrough: 'team',
      countLabel: (count, value) =>
        t('home.solutions.slo.slos', '', {
          count,
          value,
          defaultValue_one: '{{value}} SLO',
          defaultValue_other: '{{value}} SLOs',
        }),
    },
    {
      id: 'application-observability',
      entityType: 'Service',
      title: t('home.solutions.application-observability.title', 'Application Observability'),
      icon: 'application-observability',
      appId: APP_OBSERVABILITY_APP_ID,
      ownedThrough: 'namespace',
      countLabel: (count, value) =>
        t('home.solutions.application-observability.services', '', {
          count,
          value,
          defaultValue_one: '{{value}} service',
          defaultValue_other: '{{value}} services',
        }),
    },
    {
      id: 'database-observability',
      entityType: 'Database',
      title: t('home.solutions.database-observability.title', 'Database Observability'),
      icon: 'database',
      appId: DATABASE_OBSERVABILITY_APP_ID,
      ownedThrough: 'namespace',
      countLabel: (count, value) =>
        t('home.solutions.database-observability.databases', '', {
          count,
          value,
          defaultValue_one: '{{value}} database',
          defaultValue_other: '{{value}} databases',
        }),
    },
  ];
}

// The service catalog's entity types, in the order the Service Center card names them.
function catalogTypes(): Array<{ type: string; countLabel: (count: number, value: string) => string }> {
  return [
    {
      type: 'System',
      countLabel: (count, value) =>
        t('home.solutions.service-center.systems', '', {
          count,
          value,
          defaultValue_one: '{{value}} system',
          defaultValue_other: '{{value}} systems',
        }),
    },
    {
      type: 'Component',
      countLabel: (count, value) =>
        t('home.solutions.service-center.components', '', {
          count,
          value,
          defaultValue_one: '{{value}} component',
          defaultValue_other: '{{value}} components',
        }),
    },
    {
      type: 'API',
      countLabel: (count, value) =>
        t('home.solutions.service-center.apis', '', {
          count,
          value,
          defaultValue_one: '{{value}} API',
          defaultValue_other: '{{value}} APIs',
        }),
    },
    {
      type: 'Resource',
      countLabel: (count, value) =>
        t('home.solutions.service-center.resources', '', {
          count,
          value,
          defaultValue_one: '{{value}} resource',
          defaultValue_other: '{{value}} resources',
        }),
    },
    {
      type: 'Domain',
      countLabel: (count, value) =>
        t('home.solutions.service-center.domains', '', {
          count,
          value,
          defaultValue_one: '{{value}} domain',
          defaultValue_other: '{{value}} domains',
        }),
    },
  ];
}

async function openAppCta(appId: string, appName: string, path = ''): Promise<SolutionCta<'open_solution'> | null> {
  const page = await accessibleAppPage(appId, path);
  return page
    ? { label: openAppLabel(appName), href: locationUtil.assureBaseUrl(page), action: 'open_solution' }
    : null;
}

// The part of a type's count in the groups that are the owners' own.
function countWhere(counts: EntityCounts, isOwn: OwnGroup): EntityCount {
  const own = { total: 0, withInsights: 0 };
  for (const [group, count] of counts.byGroup) {
    if (isOwn(group)) {
      own.total += count.total;
      own.withInsights += count.withInsights;
    }
  }
  return own;
}

// Under a card's count: what traces its entities to the owners.
function scopeNote(ownedThrough: Ownership): string {
  return ownedThrough === 'namespace'
    ? t('home.solutions.knowledge-graph.owned', 'In namespaces your teams own')
    : t('home.solutions.knowledge-graph.labelled', 'Labelled for your teams');
}

/**
 * The Overview cards the Knowledge Graph fills in with what traces to `team`: the team the
 * homepage is viewed as, or for '' the signed-in user's teams. A card exists only for entities
 * that do: the homepage shows nothing that no team of the viewer owns. Construction starts no
 * request; the cards that count entities share one datasource lookup and one count.
 */
export function knowledgeGraphSolutions(team = ''): Array<Solution<KnowledgeGraphCardId>> {
  const cards = knowledgeGraphCards();
  const datasource = memoize(knowledgeGraphDatasource);
  // For each kind of ownership, what tells the owners' groups apart; null when the owners have
  // nothing to match them with.
  const ownGroups = memoize(async (): Promise<Record<Ownership, OwnGroup | null>> => {
    const [namespaces, teamNames] = await Promise.all([ownedNamespaces(team), ownTeamNames(team)]);
    const owned = new Set(namespaces);
    const pattern = tolerantTeamsPattern(teamNames);
    const teamLabel = pattern === null ? null : teamLabelRegex(pattern);
    return {
      namespace: owned.size > 0 ? (namespace) => owned.has(namespace) : null,
      team: teamLabel && ((label) => teamLabel.test(label)),
    };
  });
  // Each type split by what traces its entities to an owner. Null when no count could hold
  // anything of the owners': the stack has no graph, or they have nothing to match a group with.
  const counts = memoize(async (): Promise<Record<string, EntityCounts> | null> => {
    const [ds, own] = await Promise.all([datasource(), ownGroups()]);
    const traceable = cards.filter((card) => own[card.ownedThrough] !== null);
    if (!ds || traceable.length === 0) {
      return null;
    }
    return fetchEntityCounts(
      ds,
      traceable.map((card) => ({ entityType: card.entityType, groupBy: OWNERSHIP_PROPERTY[card.ownedThrough] }))
    );
  });
  return [
    ...cards.map((card) => entityCountSolution(card, datasource, counts, ownGroups)),
    serviceCenterSolution(datasource, team),
  ];
}

function entityCountSolution(
  card: KnowledgeGraphCard,
  datasource: () => Promise<DataSourceInstanceListItem | null>,
  counts: () => Promise<Record<string, EntityCounts> | null>,
  ownGroups: () => Promise<Record<Ownership, OwnGroup | null>>
): Solution<KnowledgeGraphCardId> {
  // The owners' entities of the type. Null when none trace to them: the card is then left out.
  const count = memoize(async (): Promise<EntityCount | null> => {
    const isOwn = (await ownGroups())[card.ownedThrough];
    const stack = isOwn && (await counts())?.[card.entityType];
    if (!isOwn || !stack) {
      return null;
    }
    const own = countWhere(stack, isOwn);
    return own.total > 0 ? own : null;
  });

  return {
    id: card.id,
    title: card.title,
    icon: card.icon,
    signal: async () => {
      try {
        return (await count()) ? 'active' : 'inactive';
      } catch {
        return 'unknown';
      }
    },
    // Live only while the graph holds entities of the type that trace to the owners.
    datasource: async () => ((await count()) ? datasource() : null),
    needsAttention: async () => ((await count())?.withInsights ?? 0) > 0,
    stats: async () => {
      const found = await count();
      return (
        found && {
          primary: card.countLabel(found.total, formatted(found.total)),
          secondary: scopeNote(card.ownedThrough),
        }
      );
    },
    refinedStats: async () => null,
    sparkline: async () => null,
    alert: async () => {
      const found = await count();
      if (!found || found.withInsights <= 0) {
        return null;
      }
      return {
        primary: t(
          'home.solutions.knowledge-graph.with-insights',
          '{{value}} with failure, error or saturation insights · last hour',
          { value: formatted(found.withInsights) }
        ),
      };
    },
    cta: () => openAppCta(card.appId, card.title),
    offer: async () => null,
  };
}

/** The service catalog as the owners own it. The card exists only when they own something there. */
function serviceCenterSolution(
  datasource: () => Promise<DataSourceInstanceListItem | null>,
  team: string
): Solution<KnowledgeGraphCardId> {
  const title = t('home.solutions.service-center.title', 'Service Center');
  // What the owners own in the catalog, one counted label per type they own any of.
  const owned = memoize(async (): Promise<string[]> => {
    const counts = await ownedEntityCounts(team);
    return catalogTypes().flatMap(({ type, countLabel }) => {
      const count = counts[type] ?? 0;
      return count > 0 ? [countLabel(count, formatted(count))] : [];
    });
  });

  return {
    id: 'service-center',
    title,
    icon: 'sitemap',
    signal: async () => ((await owned()).length > 0 ? 'active' : 'inactive'),
    datasource: async () => ((await owned()).length > 0 ? datasource() : null),
    needsAttention: async () => false,
    stats: async () => {
      const [primary, ...others] = await owned();
      if (!primary) {
        return null;
      }
      return {
        primary,
        secondary: [t('home.solutions.service-center.owned', 'Owned by your teams'), ...others].join(' · '),
      };
    },
    refinedStats: async () => null,
    sparkline: async () => null,
    alert: async () => null,
    cta: () => openAppCta(SERVICECENTER_APP_ID, title, '/services'),
    offer: async () => null,
  };
}

const NO_CARDS: Array<Solution<KnowledgeGraphCardId>> = [];

/**
 * The Knowledge Graph cards while the graph scope is on, for the team the homepage is viewed as;
 * a stable empty list otherwise.
 */
export function useKnowledgeGraphSolutions(): Array<Solution<KnowledgeGraphCardId>> {
  const scopeOn = useFlagGrafanaHomepageKnowledgeGraphScope();
  // The Knowledge Graph datasource does not serve multi-tenant stacks yet.
  const multiTenant = useFlagGrafanaMultiTenantHomepage();
  const enabled = scopeOn && !multiTenant;
  const viewedTeam = useViewedTeam();
  return useMemo(() => (enabled ? knowledgeGraphSolutions(viewedTeam) : NO_CARDS), [enabled, viewedTeam]);
}
