import { type KgEntity } from '../kg/kgTypes';
import { type KgWorkload } from '../kg/kgWorkload';

import { type TargetFilter } from './mapEntityToFilters';
import { type TelemetrySignal } from './telemetryTypes';

type IdentityEntity = Pick<KgEntity, 'name' | 'type' | 'properties'>;

const LOGS_SERVICE_LABEL = 'service_name';
const TRACES_SERVICE_ATTRIBUTE = 'resource.service.name';

function text(value: string | number | undefined): string | undefined {
  const trimmed = value === undefined ? '' : String(value).trim();
  return trimmed === '' ? undefined : trimmed;
}

const equals = (key: string, value: string): TargetFilter => ({ key, value, operator: '=', kind: 'label' });

/**
 * The selectors to try after the telemetry config's own, when the config's finds nothing. They name the service by
 * the label its signal's drilldown app opens a service on: `service_name` in Loki, and `resource.service.name` in
 * Tempo. The value is the `otel_service` property when the entity has one, which is the name the service reports
 * its telemetry under. A Kubernetes entity has none, so logs use its name, and traces have no alternative because
 * the name Tempo holds for such a workload does not follow the entity name. Profiles have none, because
 * `resolveProfileServiceName` already picks the Pyroscope value.
 */
export function serviceIdentityFilters(signal: TelemetrySignal, entity: IdentityEntity): TargetFilter[][] {
  if (entity.type !== 'Service') {
    return [];
  }
  const otelService = text(entity.properties.otel_service);

  switch (signal) {
    case 'log': {
      const value = otelService ?? text(entity.name);
      return value === undefined ? [] : [[equals(LOGS_SERVICE_LABEL, value)]];
    }
    case 'trace':
      return otelService === undefined ? [] : [[equals(TRACES_SERVICE_ATTRIBUTE, otelService)]];
    case 'profile':
    case 'metric':
      return [];
  }
}

/**
 * The log stream of the workload a service runs on, as the Knowledge Graph reads it: the workload's cluster and
 * namespace through the log config, plus its container, which the config does not map and which keeps the selector
 * to that workload and not to the whole namespace. A workload without a namespace and a container gives none,
 * because a selector on the cluster alone would show every workload in it.
 */
export function workloadLogFilters(workload: KgWorkload): TargetFilter[][] {
  const namespace = text(workload.namespace);
  const container = text(workload.container);
  if (namespace === undefined || container === undefined) {
    return [];
  }
  const cluster = text(workload.cluster);
  return [
    [
      ...(cluster === undefined ? [] : [equals('cluster', cluster)]),
      equals('namespace', namespace),
      equals('container', container),
    ],
  ];
}
