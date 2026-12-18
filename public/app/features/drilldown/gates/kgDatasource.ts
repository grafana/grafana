import { getDataSourceInstanceList } from '@grafana/runtime';

export const KG_DATASOURCE_TYPE = 'grafana-knowledgegraph-datasource';

// Grafana Cloud provisions this uid; it breaks the tie when a stack has several Knowledge Graph datasources.
export const KG_PROVISIONED_UID = 'grafanacloud-knowledgegraph';

/**
 * Returns the uid of the Knowledge Graph datasource to use, or undefined when the stack has none.
 * A single instance is used as is. With several, the provisioned uid wins and any other
 * arrangement is ambiguous, so it reads as unavailable.
 */
export async function findKnowledgeGraphDatasource(): Promise<string | undefined> {
  const list = await getDataSourceInstanceList({
    type: KG_DATASOURCE_TYPE,
    // Without `all`, the list drops a plugin that sets none of metrics, annotations, tracing, logs or alerting,
    // so a flag change in the Knowledge Graph plugin would hide its datasource from this gate.
    all: true,
    // The built-in -- Grafana -- source is appended to most lists and is never a Knowledge Graph.
    filter: (ds) => ds.meta.id === KG_DATASOURCE_TYPE,
  });

  if (list.length === 1) {
    return list[0].uid;
  }
  return list.find((ds) => ds.uid === KG_PROVISIONED_UID)?.uid;
}
