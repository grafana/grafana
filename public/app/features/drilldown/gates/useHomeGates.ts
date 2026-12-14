import { useAsync } from 'react-use';

import { useAssistant } from '@grafana/assistant';

import { fetchStackReadiness } from '../kg/stackStatus';

import { findKnowledgeGraphDatasource } from './kgDatasource';

export type HomeGates =
  | { status: 'loading' }
  | { status: 'unavailable' }
  | { status: 'ready'; kgDatasourceUid: string };

/**
 * Recommendations and Your services need the Grafana Assistant and a Knowledge Graph that is ready to
 * answer: a datasource exists and its graph is complete and enabled. Sections render only on `ready`;
 * `loading` lets them show a skeleton so the layout does not jump once the lookups settle.
 */
export function useHomeGates(): HomeGates {
  const { isAvailable, isLoading, openAssistant } = useAssistant();
  const assistantAvailable = isAvailable && openAssistant != null;

  // The assistant is part of the dependencies so the lookups run once it becomes available, and a stack
  // without the assistant never calls the Knowledge Graph.
  const kg = useAsync(async () => {
    if (!assistantAvailable) {
      return undefined;
    }
    const uid = await findKnowledgeGraphDatasource();
    if (!uid) {
      return undefined;
    }
    const readiness = await fetchStackReadiness(uid);
    return readiness.state === 'ready' ? uid : undefined;
  }, [assistantAvailable]);

  if (isLoading || kg.loading) {
    return { status: 'loading' };
  }

  if (kg.error || !kg.value) {
    return { status: 'unavailable' };
  }

  return { status: 'ready', kgDatasourceUid: kg.value };
}
