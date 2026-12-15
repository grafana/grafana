import { type Signal } from '../datasources/dataSources';
import { type TargetFilter } from '../telemetry/mapEntityToFilters';

/**
 * The labels each signal can hold a service name in, most common first. The first is the label a service is looked up
 * by in a signal the user did not choose a label for.
 */
export const SERVICE_LABELS: Record<Signal, readonly string[]> = {
  metrics: ['service_name', 'job', 'service'],
  logs: ['service_name', 'service', 'app', 'container'],
  traces: ['resource.service.name', 'span.service_name'],
  profiles: ['service_name'],
};

const JOB = 'job';

export interface ServiceName {
  service: string;
  /** The namespace a value carried with the name, such as the `shop` of the job `shop/banking`. */
  namespace?: string;
}

/**
 * The service a label value names. Most labels hold the name alone. A `job` holds `<namespace>/<service>`, and a
 * profiling job can carry a prefix before them, as in `ebpf/shop/banking`, so the service is the last segment and the
 * namespace the one before it. A blank value names nothing.
 */
export function parseServiceValue(label: string, value: string): ServiceName | undefined {
  const text = value.trim();
  if (text === '') {
    return undefined;
  }
  if (label !== JOB) {
    return { service: text };
  }
  const parts = text.split('/').filter((part) => part !== '');
  const service = parts.at(-1);
  if (service === undefined) {
    return undefined;
  }
  const namespace = parts.at(-2);
  return namespace === undefined ? { service } : { service, namespace };
}

const equals = (key: string, value: string): TargetFilter => ({ key, value, operator: '=', kind: 'label' });

const regexEscape = (value: string) => value.replace(/[.*+?^${}()|[\]\\]/g, '\\$&');

/**
 * The filter that finds a service by a label. A `job` is `<namespace>/<service>`, so it takes the namespace when it is
 * known and otherwise matches the service under any namespace. Prometheus anchors a regular expression, so the
 * optional prefix matches both `banking` and `shop/banking`.
 */
function filterFor(label: string, { service, namespace }: ServiceName): TargetFilter {
  if (label !== JOB) {
    return equals(label, service);
  }
  return namespace === undefined
    ? { key: JOB, value: `(.+/)?${regexEscape(service)}`, operator: '=~', kind: 'label' }
    : equals(JOB, `${namespace}/${service}`);
}

export interface PickedService {
  signal: Signal;
  label: string;
  value: string;
}

export interface Translation extends ServiceName {
  /** The filter that finds the service in each signal. */
  filters: Record<Signal, TargetFilter>;
}

/**
 * Translates the label a user picked in one signal into the label of every signal. The signal the service was picked
 * in keeps the label and the value as listed, so its panel finds what the user saw. Every other signal uses the label
 * the user chose for it, else the first label in `SERVICE_LABELS`, with the service name parsed from the value. A label
 * outside the table is used as it is, and its value is taken as the name. A blank value gives no translation.
 */
export function translateServiceLabel(
  picked: PickedService,
  chosen: Partial<Record<Signal, string>> = {}
): Translation | undefined {
  const name = parseServiceValue(picked.label, picked.value);
  if (name === undefined) {
    return undefined;
  }
  const filterIn = (signal: Signal): TargetFilter =>
    signal === picked.signal
      ? equals(picked.label, picked.value.trim())
      : filterFor(chosen[signal] ?? SERVICE_LABELS[signal][0], name);

  return {
    ...name,
    filters: {
      metrics: filterIn('metrics'),
      logs: filterIn('logs'),
      traces: filterIn('traces'),
      profiles: filterIn('profiles'),
    },
  };
}
