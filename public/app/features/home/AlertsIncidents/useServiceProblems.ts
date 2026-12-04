import { useAsync, useAsyncRetry } from 'react-use';

import { ASSERTS_APP_ID } from 'app/core/appPluginIds';

import { ownedNamespaces } from '../ownedScope';
import {
  type EntityWithProblems,
  fetchEntitiesWithProblems,
  knowledgeGraphDatasource,
} from '../solutions/knowledgeGraphData';
import { accessibleAppPage } from '../solutions/pluginPages';
import { useViewedTeam } from '../useViewedTeam';

import { HOME_CARD_MAX_ITEMS } from './constants';

const ENTITY_TYPE = 'Service';

/** A service with problem insights, and where its insights open when the user can open them. */
export interface ServiceWithProblems extends EntityWithProblems {
  href?: string;
}

const NO_SERVICES: ServiceWithProblems[] = [];

// The service's insights in the Knowledge Graph app, over the window the list reads. The page
// filters by each part of the scope and picks the entity out by name within it.
function insightsHref(page: string, { name, scope }: EntityWithProblems): string {
  const params = new URLSearchParams({ start: 'now-1h', end: 'now' });
  const scopeParams = [
    ['env', 'env'],
    ['namespace', 'ns'],
    ['site', 'site'],
  ] as const;
  for (const [part, short] of scopeParams) {
    const value = scope[part];
    if (value !== undefined) {
      params.set(`${part}[0]`, value);
      params.set(`we[0][sc][${short}]`, value);
    }
  }
  params.set('we[0][n]', name);
  params.set('we[0][tp]', ENTITY_TYPE);
  params.set('view', 'BY_ENTITY');
  return `${page}?${params}`;
}

/**
 * Whether there are service problems to list for the team the homepage is viewed as, or for the
 * user's teams: they own a namespace, which is what the list is scoped by. Undefined until the
 * Knowledge Graph has said.
 */
export function useServiceProblemsOffered(): boolean | undefined {
  const viewedTeam = useViewedTeam();
  const { value: namespaces } = useAsync(() => ownedNamespaces(viewedTeam), [viewedTeam]);
  return namespaces && namespaces.length > 0;
}

/**
 * The services with problem insights in the namespaces the viewed team owns, or the user's teams,
 * worst first. The search behind it takes seconds and answers in megabytes for a team with many
 * namespaces, so mount this only where the list shows.
 */
export function useServiceProblems() {
  const viewedTeam = useViewedTeam();
  const { value, loading, error, retry } = useAsyncRetry(async (): Promise<ServiceWithProblems[]> => {
    const [namespaces, datasource, insightsPage] = await Promise.all([
      ownedNamespaces(viewedTeam),
      knowledgeGraphDatasource(),
      // Null for a user who cannot open the Knowledge Graph app: the services then list as plain text.
      accessibleAppPage(ASSERTS_APP_ID, '/assertions'),
    ]);
    if (!datasource || namespaces.length === 0) {
      return NO_SERVICES;
    }
    const services = await fetchEntitiesWithProblems(datasource, ENTITY_TYPE, namespaces);
    return services.slice(0, HOME_CARD_MAX_ITEMS).map((service) => ({
      ...service,
      href: insightsPage === null ? undefined : insightsHref(insightsPage, service),
    }));
  }, [viewedTeam]);

  return { services: value ?? NO_SERVICES, loading, error, refetch: retry };
}
