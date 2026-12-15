import { knowledgeGraphDatasource } from '../knowledgeGraph/mockKnowledgeGraphApi';

import { type Owners } from './owners';
import { type TeamScope } from './teamScope';

/** Owners that own nothing and go by no name; override what the test observes. */
export function stubOwners(overrides: Partial<Owners> = {}): Owners {
  return {
    datasource: knowledgeGraphDatasource,
    team: null,
    namespaces: async () => [],
    teamNames: async () => [],
    entityCounts: async () => ({}),
    ...overrides,
  };
}

/** A team scope that keeps the homepage to {@link stubOwners}. */
export function stubTeamScope(overrides: Partial<Owners> = {}): Extract<TeamScope, { status: 'on' }> {
  return { status: 'on', owners: stubOwners(overrides) };
}
