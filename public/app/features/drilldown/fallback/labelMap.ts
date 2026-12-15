import { type Signal } from '../datasources/dataSources';
import { type TargetFilter } from '../telemetry/mapEntityToFilters';

/**
 * The labels each signal can hold a service name in. The first is the label a service is looked up by in a signal the
 * user did not choose a label for. A `job` is `<namespace>/<service>`, which tells services of the same name in
 * different namespaces apart, so it comes first for metrics.
 */
export const SERVICE_LABELS: Record<Signal, readonly string[]> = {
  metrics: ['job', 'service', 'service_name'],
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

// The values of these labels are paths. A job is `<namespace>/<service>`. On ops, most Loki `service_name` values are
// `<namespace>/<service>` and Pyroscope's are `<namespace>/<service>` or `ebpf/<namespace>/<service>`.
function holdsPath(signal: Signal, label: string): boolean {
  return label === JOB || (label === 'service_name' && (signal === 'logs' || signal === 'profiles'));
}

/**
 * The service a label value names. A label that holds a path names the service by the last segment and the namespace by
 * the one before it, and drops any prefix before them. Any other label holds the name alone. A blank value names
 * nothing.
 */
export function parseServiceValue(signal: Signal, label: string, value: string): ServiceName | undefined {
  const text = value.trim();
  if (text === '') {
    return undefined;
  }
  if (!holdsPath(signal, label)) {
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

export type ValueMatch =
  | { status: 'found'; value: string }
  // More than one value fits and nothing tells them apart, so none is chosen.
  | { status: 'ambiguous'; values: string[] }
  | { status: 'not-found' };

/**
 * The value a data source holds for a service, chosen from the values of one label. The first rule that fits decides.
 * With a namespace: `<namespace>/<service>`, then the same with a prefix before it, then the service alone, which
 * traces hold. Without one: the service alone, then any `<...>/<service>`. A value that only contains the name never
 * fits, and another namespace's service of the same name never fits a service with a namespace. A rule that fits
 * several values gives no choice, because a panel would then show another service's data as this one's.
 */
export function matchServiceValue({ service, namespace }: ServiceName, values: readonly string[]): ValueMatch {
  const rules: Array<(value: string) => boolean> =
    namespace === undefined
      ? [(value) => value === service, (value) => value.endsWith(`/${service}`)]
      : [
          (value) => value === `${namespace}/${service}`,
          (value) => value.endsWith(`/${namespace}/${service}`),
          (value) => value === service,
        ];

  for (const fits of rules) {
    const fitting = [...new Set(values.filter(fits))];
    if (fitting.length === 1) {
      return { status: 'found', value: fitting[0] };
    }
    if (fitting.length > 1) {
      return { status: 'ambiguous', values: fitting };
    }
  }
  return { status: 'not-found' };
}

const equals = (key: string, value: string): TargetFilter => ({ key, value, operator: '=', kind: 'label' });

export interface PickedService {
  signal: Signal;
  label: string;
  value: string;
}

export type SignalFilter =
  // The picked signal's own filter, or the value the data source holds for the service.
  | { status: 'found'; filter: TargetFilter }
  // The data source's values were not available, so the filter uses the service name as it is. It can only select
  // that exact value, so it finds nothing rather than another service.
  | { status: 'unchecked'; filter: TargetFilter }
  | { status: 'ambiguous'; label: string; values: string[] }
  | { status: 'not-found'; label: string };

export interface Translation extends ServiceName {
  /** How the service is found in each signal. */
  filters: Record<Signal, SignalFilter>;
}

/**
 * Translates the label a user picked in one signal into the label of every signal. The signal the service was picked
 * in keeps the label and the value as listed, so its panel finds what the user saw. Every other signal uses the label
 * the user chose for it, else the first in `SERVICE_LABELS`, and the value its data source holds for the service.
 * `valuesBySignal` holds the values of the label each signal uses, such as the answer of `discoverServices`. A signal
 * with none is left unchecked. A blank value gives no translation.
 */
export function translateServiceLabel(
  picked: PickedService,
  valuesBySignal: Partial<Record<Signal, readonly string[]>> = {},
  chosen: Partial<Record<Signal, string>> = {}
): Translation | undefined {
  const name = parseServiceValue(picked.signal, picked.label, picked.value);
  return name === undefined
    ? undefined
    : translate(name, valuesBySignal, chosen, {
        signal: picked.signal,
        filter: equals(picked.label, picked.value.trim()),
      });
}

/**
 * Translates a service known only by its name, and its namespace when it has one, into the label of every signal. An
 * alert names its service this way, with no data source it came from, so every signal is matched against the values its
 * data source holds. The arguments are those of `translateServiceLabel`.
 */
export function translateServiceName(
  name: ServiceName,
  valuesBySignal: Partial<Record<Signal, readonly string[]>> = {},
  chosen: Partial<Record<Signal, string>> = {}
): Translation {
  return translate(name, valuesBySignal, chosen);
}

function translate(
  name: ServiceName,
  valuesBySignal: Partial<Record<Signal, readonly string[]>>,
  chosen: Partial<Record<Signal, string>>,
  own?: { signal: Signal; filter: TargetFilter }
): Translation {
  const filterIn = (signal: Signal): SignalFilter => {
    if (own !== undefined && signal === own.signal) {
      return { status: 'found', filter: own.filter };
    }
    const label = chosen[signal] ?? SERVICE_LABELS[signal][0];
    const values = valuesBySignal[signal];
    if (values === undefined) {
      return { status: 'unchecked', filter: equals(label, name.service) };
    }
    const match = matchServiceValue(name, values);
    switch (match.status) {
      case 'found':
        return { status: 'found', filter: equals(label, match.value) };
      case 'ambiguous':
        return { status: 'ambiguous', label, values: match.values };
      case 'not-found':
        return { status: 'not-found', label };
    }
  };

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
