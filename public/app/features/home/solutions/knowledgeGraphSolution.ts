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
  FRONTEND_OBSERVABILITY_APP_ID,
  SERVICECENTER_APP_ID,
  SLO_APP_ID,
} from 'app/core/appPluginIds';

import { ownedEntityCounts, ownedNamespaces, ownsNoNamespace } from '../ownedScope';

import { type EntityCount, type EntityCounts, fetchEntityCounts, knowledgeGraphDatasource } from './knowledgeGraphData';
import { accessibleAppPage, openAppLabel } from './pluginPages';
import { type KnowledgeGraphCardId, type Solution, type SolutionCta } from './types';

const formatCount = getValueFormat('short');
const formatted = (count: number) => formattedValueToString(formatCount(count));

/**
 * A card the Knowledge Graph fills in. Whether it shows, its count and its health come from the
 * graph's entities of `entityType`; this holds only what the graph does not.
 */
interface KnowledgeGraphCard {
  id: KnowledgeGraphCardId;
  entityType: string;
  title: string;
  icon: IconName;
  /** The app the card opens. */
  appId: string;
  /** The type's entities live in a namespace, so the card counts those the user's teams own when there are any. */
  namespaced: boolean;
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
      namespaced: false,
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
      namespaced: true,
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
      namespaced: true,
      countLabel: (count, value) =>
        t('home.solutions.database-observability.databases', '', {
          count,
          value,
          defaultValue_one: '{{value}} database',
          defaultValue_other: '{{value}} databases',
        }),
    },
    {
      id: 'frontend-observability',
      entityType: 'Frontend',
      title: t('home.solutions.frontend-observability.title', 'Frontend Observability'),
      icon: 'frontend-observability',
      appId: FRONTEND_OBSERVABILITY_APP_ID,
      namespaced: false,
      countLabel: (count, value) =>
        t('home.solutions.frontend-observability.apps', '', {
          count,
          value,
          defaultValue_one: '{{value}} app',
          defaultValue_other: '{{value}} apps',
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

// A type's count within `namespaces`, added up from its per-namespace rows.
function countIn(counts: EntityCounts, namespaces: string[]): EntityCount {
  const within = { total: 0, withInsights: 0 };
  for (const namespace of namespaces) {
    const count = counts.byNamespace.get(namespace);
    if (count) {
      within.total += count.total;
      within.withInsights += count.withInsights;
    }
  }
  return within;
}

/**
 * The Overview cards the Knowledge Graph fills in. Construction starts no request; the cards that
 * count entities share one datasource lookup and one count.
 */
export function knowledgeGraphSolutions(): Array<Solution<KnowledgeGraphCardId>> {
  const cards = knowledgeGraphCards();
  const datasource = memoize(knowledgeGraphDatasource);
  const counts = memoize(async (): Promise<Record<string, EntityCounts> | null> => {
    const ds = await datasource();
    if (!ds) {
      return null;
    }
    // The split by namespace is worth its rows only to a user whose teams own namespaces.
    const ownsNamespaces = (await ownedNamespaces()).length > 0;
    return fetchEntityCounts(
      ds,
      cards.map((card) => ({ entityType: card.entityType, byNamespace: card.namespaced && ownsNamespaces }))
    );
  });
  return [...cards.map((card) => entityCountSolution(card, datasource, counts)), serviceCenterSolution(datasource)];
}

function entityCountSolution(
  card: KnowledgeGraphCard,
  datasource: () => Promise<DataSourceInstanceListItem | null>,
  counts: () => Promise<Record<string, EntityCounts> | null>
): Solution<KnowledgeGraphCardId> {
  // What the card counts: the entities in the namespaces the user's teams own while there are any,
  // else the stack's. Null when the graph holds none of the type.
  const count = memoize(async (): Promise<(EntityCount & { owned: boolean }) | null> => {
    const stack = (await counts())?.[card.entityType];
    if (!stack || stack.total <= 0) {
      return null;
    }
    const owned = card.namespaced ? countIn(stack, await ownedNamespaces()) : null;
    return owned && owned.total > 0
      ? { ...owned, owned: true }
      : { total: stack.total, withInsights: stack.withInsights, owned: false };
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
    // Live only while the graph holds entities of the type.
    datasource: async () => ((await count()) ? datasource() : null),
    needsAttention: async () => ((await count())?.withInsights ?? 0) > 0,
    // A namespaced type is the user's own only through the namespaces their teams own.
    ...(card.namespaced && {
      outsideOwnScope: async () => {
        const found = await count();
        if (!found || found.owned) {
          return false;
        }
        // The stack's figures show: the teams own namespaces that hold none of the type, or the
        // graph says they own no namespace.
        return (await ownedNamespaces()).length > 0 || ownsNoNamespace();
      },
    }),
    stats: async () => {
      const found = await count();
      if (!found) {
        return null;
      }
      return {
        primary: card.countLabel(found.total, formatted(found.total)),
        secondary: found.owned ? t('home.solutions.knowledge-graph.owned', 'In namespaces your teams own') : undefined,
      };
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

/** The service catalog as the user's teams own it. The card exists only for a user whose teams own something there. */
function serviceCenterSolution(
  datasource: () => Promise<DataSourceInstanceListItem | null>
): Solution<KnowledgeGraphCardId> {
  const title = t('home.solutions.service-center.title', 'Service Center');
  // What the teams own in the catalog, one counted label per type they own any of.
  const owned = memoize(async (): Promise<string[]> => {
    const counts = await ownedEntityCounts();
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

/** The Knowledge Graph cards while the graph scope is on; a stable empty list otherwise. */
export function useKnowledgeGraphSolutions(): Array<Solution<KnowledgeGraphCardId>> {
  const scopeOn = useFlagGrafanaHomepageKnowledgeGraphScope();
  // The graph is read through a legacy /api route, which a multi-tenant stack does not serve.
  const multiTenant = useFlagGrafanaMultiTenantHomepage();
  const enabled = scopeOn && !multiTenant;
  return useMemo(() => (enabled ? knowledgeGraphSolutions() : NO_CARDS), [enabled]);
}
