import { useAsync } from 'react-use';

import { fetchStackReadiness } from '../kg/stackStatus';

import { findKnowledgeGraphDatasource } from './kgDatasource';

export type HomeGates =
  | { status: 'loading' }
  | { status: 'unavailable' }
  | { status: 'ready'; kgDatasourceUid: string };

/**
 * Recommendations and Your services need a Knowledge Graph that is ready to answer: a datasource exists and its
 * graph is complete and enabled. The Grafana Assistant is not part of this gate. The page checks it for the features
 * that use it, the question box and the Analyze buttons. Sections render only on `ready`; `loading` lets them show a
 * skeleton so the layout does not jump once the lookups settle.
 */
export function useHomeGates(): HomeGates {
  const kg = useAsync(async () => {
    const uid = await findKnowledgeGraphDatasource();
    if (!uid) {
      return undefined;
    }
    const readiness = await fetchStackReadiness(uid);
    return readiness.state === 'ready' ? uid : undefined;
  }, []);

  if (kg.loading) {
    return { status: 'loading' };
  }

  if (kg.error || !kg.value) {
    return { status: 'unavailable' };
  }

  return { status: 'ready', kgDatasourceUid: kg.value };
}
