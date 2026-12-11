import { getBackendSrv, isFetchError } from '@grafana/runtime';

import { type KgEntity, type KgInsight, type KgSearchResult, type KgSeverity, SEVERITY_RANK } from './kgTypes';

interface SearchEntity {
  id: number;
  type: string;
  name: string;
  scope?: Record<string, string>;
  properties?: Record<string, unknown>;
  assertion?: {
    severity?: string;
    assertions?: Array<{ assertionName?: string; severity?: string; category?: string }>;
  };
}

interface SearchResponse {
  data?: { entities?: SearchEntity[]; lastPage?: boolean; searchResultsMaxLimitHit?: boolean };
}

export interface SearchServicesOptions {
  datasourceUid: string;
  startMs: number;
  endMs: number;
  /** Exact entity name, which must not be blank. Omit to match every named service. */
  name?: string;
  /** Caps the entities returned, after sorting by attention. */
  limit?: number;
  signal?: AbortSignal;
}

/** The `service_type` the Knowledge Graph gives a service it only knows as the target of a connection. */
const UNINSTRUMENTED_SERVICE_TYPE = 'un-instrumented';

const nameOrder = new Intl.Collator();

function toSeverity(raw: string | undefined): KgSeverity | undefined {
  return raw === 'critical' || raw === 'warning' || raw === 'info' ? raw : undefined;
}

function toProperties(raw: Record<string, unknown> | undefined): Record<string, string | number> {
  const properties: Record<string, string | number> = {};
  for (const [key, value] of Object.entries(raw ?? {})) {
    if (typeof value === 'string' || typeof value === 'number') {
      properties[key] = value;
    }
  }
  return properties;
}

function toEntity(entity: SearchEntity): KgEntity {
  const properties = toProperties(entity.properties);
  const serviceType = properties.service_type;
  return {
    id: entity.id,
    name: entity.name,
    type: entity.type,
    env: entity.scope?.env,
    site: entity.scope?.site,
    namespace: entity.scope?.namespace,
    serviceType: typeof serviceType === 'string' ? serviceType : undefined,
    properties,
    severity: toSeverity(entity.assertion?.severity),
    insights: (entity.assertion?.assertions ?? []).flatMap((assertion): KgInsight[] =>
      assertion.assertionName
        ? [{ name: assertion.assertionName, severity: toSeverity(assertion.severity), category: assertion.category }]
        : []
    ),
  };
}

// Entities that need attention come first, then those with more insights, then by name for a stable order.
function byAttention(a: KgEntity, b: KgEntity): number {
  const rank = (entity: KgEntity) => (entity.severity ? SEVERITY_RANK[entity.severity] : 0);
  return rank(b) - rank(a) || b.insights.length - a.insights.length || nameOrder.compare(a.name, b.name);
}

/**
 * Searches Service entities in the Knowledge Graph. Failures come back as `status: 'error'` so the
 * UI can show them instead of an empty list. An aborted request rethrows, because the caller that
 * aborted it is no longer listening.
 */
export async function searchServices({
  datasourceUid,
  startMs,
  endMs,
  name,
  limit,
  signal,
}: SearchServicesOptions): Promise<KgSearchResult> {
  // The server answers 400 "Value must not be empty" to an equals matcher with a blank value. A blank name is
  // a bug in the caller, which decides whether blank input means "every service", so it throws.
  if (name !== undefined && name.trim() === '') {
    throw new Error('searchServices needs a non-blank name, or no name to match every service');
  }

  try {
    const response = await getBackendSrv().post<SearchResponse>(
      `/api/datasources/uid/${encodeURIComponent(datasourceUid)}/resources/api-server/v1/search`,
      {
        filterCriteria: [
          {
            entityType: 'Service',
            // The Knowledge Graph catalog sends this flat list. An unnamed search matches every entity with a
            // name and a named search matches the exact name. Both leave out the uninstrumented services, which
            // are connection targets with no telemetry of their own, as the catalog's own filter does. A service
            // with no job has no way to be selected in the metrics, so it is left out too.
            propertyMatchers: [
              name === undefined
                ? { id: 0, name: 'name', op: 'IS NOT NULL', type: 'String', value: '' }
                : { id: 0, name: 'name', op: '=', type: 'String', value: name },
              { id: 1, name: 'service_type', op: '<>', type: 'String', value: UNINSTRUMENTED_SERVICE_TYPE },
              { id: 2, name: 'job', op: 'IS NOT NULL', type: 'String', value: '' },
            ],
          },
        ],
        timeCriteria: { start: startMs, end: endMs },
      },
      { showErrorAlert: false, abortSignal: signal }
    );

    const sorted = (response.data?.entities ?? []).map(toEntity).sort(byAttention);
    const entities = limit === undefined ? sorted : sorted.slice(0, limit);
    const capped = response.data?.searchResultsMaxLimitHit === true;
    return {
      status: 'ok',
      entities,
      complete: response.data?.lastPage !== false && !capped && entities.length === sorted.length,
      capped,
    };
  } catch (error) {
    if (signal?.aborted) {
      throw error;
    }
    if (isFetchError(error)) {
      return {
        status: 'error',
        httpStatus: error.status,
        message: error.data?.message ?? error.statusText ?? `HTTP ${error.status}`,
      };
    }
    return { status: 'error', message: error instanceof Error ? error.message : String(error) };
  }
}
