import { memoize } from 'micro-memoize';

import { type DataSourceInstanceListItem, type IconName, locationUtil } from '@grafana/data';
import { t } from '@grafana/i18n';
import {
  APP_OBSERVABILITY_APP_ID,
  DATABASE_OBSERVABILITY_APP_ID,
  SERVICECENTER_APP_ID,
  SLO_APP_ID,
} from 'app/core/appPluginIds';

import { type EntityCount, fetchEntityCounts } from '../knowledgeGraph/knowledgeGraphApi';
import { type Owners } from '../teamScope/owners';
import { teamLabelRegex, tolerantTeamsPattern } from '../teamScope/teamLabel';

import { formatCount } from './formatCount';
import { accessibleAppPage, openAppLabel } from './pluginPages';
import { type KnowledgeGraphCardId, type KnowledgeGraphSolution, type SolutionCta } from './types';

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
function countWhere(byGroup: Map<string, EntityCount>, isOwn: OwnGroup): EntityCount {
  const own = { total: 0, withInsights: 0 };
  for (const [group, count] of byGroup) {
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
 * The Overview cards the Knowledge Graph fills in with what traces to `owners`. A card exists only
 * for entities that do: the homepage shows nothing that no team of the viewer owns. Construction
 * starts no request; the cards that count entities share one count.
 */
export function knowledgeGraphSolutions(owners: Owners): KnowledgeGraphSolution[] {
  const cards = knowledgeGraphCards();
  // For each kind of ownership, what tells the owners' groups apart; null when the owners have
  // nothing to match them with.
  const ownGroups = memoize(async (): Promise<Record<Ownership, OwnGroup | null>> => {
    const [namespaces, teamNames] = await Promise.all([owners.namespaces(), owners.teamNames()]);
    const owned = new Set(namespaces);
    const pattern = tolerantTeamsPattern(teamNames);
    const teamLabel = pattern === null ? null : teamLabelRegex(pattern);
    return {
      namespace: owned.size > 0 ? (namespace) => owned.has(namespace) : null,
      team: teamLabel && ((label) => teamLabel.test(label)),
    };
  });
  // The owners' entities behind each card, from one count of the types that could hold any, each
  // split by what traces its entities to an owner. A card with none has no entry.
  const ownCounts = memoize(async (): Promise<Partial<Record<KnowledgeGraphCardId, EntityCount>>> => {
    const own = await ownGroups();
    const traceable = cards.flatMap((card) => {
      const isOwn = own[card.ownedThrough];
      return isOwn ? [{ card, isOwn }] : [];
    });
    if (traceable.length === 0) {
      return {};
    }
    const counts = await fetchEntityCounts(
      owners.datasource,
      traceable.map(({ card }) => ({ entityType: card.entityType, groupBy: OWNERSHIP_PROPERTY[card.ownedThrough] }))
    );
    const found: Partial<Record<KnowledgeGraphCardId, EntityCount>> = {};
    for (const { card, isOwn } of traceable) {
      const count = countWhere(counts[card.entityType], isOwn);
      if (count.total > 0) {
        found[card.id] = count;
      }
    }
    return found;
  });
  return [
    ...cards.map((card) =>
      entityCountSolution(card, owners.datasource, async () => (await ownCounts())[card.id] ?? null)
    ),
    serviceCenterSolution(owners),
  ];
}

function entityCountSolution(
  card: KnowledgeGraphCard,
  datasource: DataSourceInstanceListItem,
  /** The owners' entities of the card's type. Null when none trace to them: the card is then left out. */
  count: () => Promise<EntityCount | null>
): KnowledgeGraphSolution {
  return {
    id: card.id,
    title: card.title,
    icon: card.icon,
    // Live only while the graph holds entities of the type that trace to the owners.
    datasource: async () => ((await count()) ? datasource : null),
    needsAttention: async () => ((await count())?.withInsights ?? 0) > 0,
    stats: async () => {
      const found = await count();
      return (
        found && {
          primary: card.countLabel(found.total, formatCount(found.total)),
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
          { value: formatCount(found.withInsights) }
        ),
      };
    },
    cta: () => openAppCta(card.appId, card.title),
    offer: async () => null,
  };
}

/** The service catalog as the owners own it. The card exists only when they own something there. */
function serviceCenterSolution(owners: Owners): KnowledgeGraphSolution {
  const title = t('home.solutions.service-center.title', 'Service Center');
  // What the owners own in the catalog, one counted label per type they own any of.
  const owned = memoize(async (): Promise<string[]> => {
    const counts = await owners.entityCounts();
    return catalogTypes().flatMap(({ type, countLabel }) => {
      const count = counts[type] ?? 0;
      return count > 0 ? [countLabel(count, formatCount(count))] : [];
    });
  });

  return {
    id: 'service-center',
    title,
    icon: 'sitemap',
    datasource: async () => ((await owned()).length > 0 ? owners.datasource : null),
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
