import { getBackendSrv } from '@grafana/runtime';

import { type Signal } from '../datasources/dataSources';
import { type PanelRange } from '../panels/panelClient';

import {
  distinct,
  envelopeValues,
  type ErrorResult,
  isRecord,
  proxy,
  seconds,
  toErrorResult,
} from './discoverServices';

export type DiscoveredLabels =
  // The label names the data source holds, each once, in alphabetical order.
  { status: 'ok'; labels: string[] } | ErrorResult;

export interface DiscoverLabelsOptions {
  signal: Signal;
  datasourceUid: string;
  range: PanelRange;
  abortSignal?: AbortSignal;
}

// Tempo groups the attribute names by scope and leaves the scope off the names, so `service.name` in the resource scope
// is `resource.service.name` in a query.
const TEMPO_SCOPES = ['resource', 'span'] as const;

function tempoNames(body: unknown): string[] {
  if (!isRecord(body) || !Array.isArray(body.scopes)) {
    throw new Error('Unexpected response');
  }
  return body.scopes.flatMap((scope) =>
    isRecord(scope) && typeof scope.name === 'string' && Array.isArray(scope.tags)
      ? scope.tags.filter((tag): tag is string => typeof tag === 'string').map((tag) => `${scope.name}.${tag}`)
      : []
  );
}

async function load({ signal, datasourceUid, range, abortSignal }: DiscoverLabelsOptions): Promise<string[]> {
  const options = { showErrorAlert: false, abortSignal };

  switch (signal) {
    case 'metrics':
      return envelopeValues(
        await getBackendSrv().get(
          proxy(datasourceUid, 'api/v1/labels'),
          { start: seconds(range.startMs), end: seconds(range.endMs) },
          undefined,
          options
        )
      );
    case 'logs':
      // Loki takes nanosecond times.
      return envelopeValues(
        await getBackendSrv().get(
          proxy(datasourceUid, 'loki/api/v1/labels'),
          { start: `${seconds(range.startMs)}000000000`, end: `${seconds(range.endMs)}000000000` },
          undefined,
          options
        )
      );
    case 'traces': {
      // Without a scope Tempo answers with every attribute of every scope, which can be a hundred thousand characters.
      const scopes = await Promise.all(
        TEMPO_SCOPES.map(async (scope) =>
          tempoNames(
            await getBackendSrv().get(
              proxy(datasourceUid, 'api/v2/search/tags'),
              { scope, start: seconds(range.startMs), end: seconds(range.endMs) },
              undefined,
              options
            )
          )
        )
      );
      return scopes.flat();
    }
    case 'profiles': {
      const body: unknown = await getBackendSrv().post(
        proxy(datasourceUid, 'querier.v1.QuerierService/LabelNames'),
        { matchers: [], start: range.startMs, end: range.endMs },
        options
      );
      if (!isRecord(body) || !Array.isArray(body.names)) {
        throw new Error('Unexpected response');
      }
      return body.names.filter((name): name is string => typeof name === 'string');
    }
  }
}

/**
 * Lists the label names a data source holds over a time range, so a picker can say which labels exist. A failed request
 * is returned as a result, and an aborted one rethrows.
 */
export async function discoverLabels(options: DiscoverLabelsOptions): Promise<DiscoveredLabels> {
  try {
    return { status: 'ok', labels: distinct(await load(options)) };
  } catch (error) {
    return toErrorResult(error, options.abortSignal);
  }
}
