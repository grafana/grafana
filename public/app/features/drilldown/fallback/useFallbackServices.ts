import { useMemo } from 'react';
import { useAsync } from 'react-use';

import { getDataSourceInstanceList, getDefaultDataSourceInstanceListItem } from '@grafana/runtime';

import { type DataSourceChoices, SIGNAL_TYPES, SIGNALS, type Signal } from '../datasources/dataSources';
import { type PanelRange } from '../panels/panelClient';
import { type ServiceTargets } from '../telemetry/useSignalTargets';

import { buildFallbackTargets } from './buildTargets';
import { type DiscoveredServices, discoverServices } from './discoverServices';
import { translateServiceLabel } from './labelMap';

/** How many services are shown at once. A data source can hold thousands, and each shown service runs four queries. */
export const SERVICES_SHOWN = 10;
/** The most values read from a data source. Prometheus stops at the same number. */
export const MAX_VALUES = 10_000;

export interface FallbackService {
  /** The value as the data source lists it. */
  value: string;
  name: string;
  namespace?: string;
  targets: ServiceTargets;
}

/** What is known about the values of another signal's label, which the service is matched against. */
export type OtherSignalNote = 'no-data-source' | 'error' | 'no-values';

export type FallbackServicesState =
  | { status: 'loading' }
  | { status: 'error'; message: string }
  | {
      status: 'ready';
      /** The services shown: the first of those matching the search. */
      services: FallbackService[];
      /** How many values match the search, up to `MAX_VALUES`. */
      matching: number;
      /** The data source held more than `MAX_VALUES` values, so the rest are not listed. */
      capped: boolean;
      /** The other signals whose values could not be used, and why. Their panels select the service name as it is. */
      notes: Partial<Record<Signal, OtherSignalNote>>;
    };

export interface UseFallbackServicesOptions {
  range: PanelRange;
  /** The signal whose data source the services are listed from. */
  signal: Signal;
  /** The label that holds the service name in each signal. */
  labels: Record<Signal, string>;
  /** The data sources the user chose. A signal with none reads the org default when it is of that type. */
  datasourceChoices: DataSourceChoices;
  /** Only the services whose value contains this text are listed, ignoring case. */
  search: string;
}

async function defaultUidOfType(type: string): Promise<string | undefined> {
  // A type with no data source can come back with data sources of other types, so the type is checked.
  const items = (await getDataSourceInstanceList({ type })).filter((item) => item.type === type);
  // The org default is one data source for all types, so most types have none. A type with none is left unset, because
  // choosing the first of the list reads a data source the user never picked.
  return (await getDefaultDataSourceInstanceListItem(items))?.uid;
}

/** The data source each signal reads: the one chosen, else the org default when it is of that type. A signal with neither has none. */
export async function resolveDatasourceUids(choices: DataSourceChoices): Promise<Partial<Record<Signal, string>>> {
  const found = await Promise.all(
    SIGNALS.map(
      async (signal) => [signal, choices[signal] ?? (await defaultUidOfType(SIGNAL_TYPES[signal][0]))] as const
    )
  );
  return Object.fromEntries(found.flatMap(([signal, uid]) => (uid === undefined ? [] : [[signal, uid]])));
}

export interface Discovery {
  uids: Partial<Record<Signal, string>>;
  answers: Partial<Record<Signal, DiscoveredServices>>;
}

/**
 * Reads the values of the label of each signal from its data source: the one chosen, else the org default when it is of that
 * type. A signal with no data source has no answer.
 */
export async function discoverAll(
  datasourceChoices: DataSourceChoices,
  labels: Record<Signal, string>,
  range: PanelRange
): Promise<Discovery> {
  const uids = await resolveDatasourceUids(datasourceChoices);
  const answers = await Promise.all(
    SIGNALS.map(async (one) => {
      const datasourceUid = uids[one];
      return datasourceUid === undefined
        ? ([one, undefined] as const)
        : ([one, await discoverServices({ signal: one, datasourceUid, label: labels[one], range })] as const);
    })
  );
  return {
    uids,
    answers: Object.fromEntries(answers.flatMap(([one, answer]) => (answer === undefined ? [] : [[one, answer]]))),
  };
}

/**
 * The services a data source holds under a label, as targets the service panels read. It lists the values of the
 * label in the chosen signal's data source, and reads the values of the other signals' labels so each shown service
 * is matched against what every data source holds for it. The first `SERVICES_SHOWN` values that contain the search
 * are shown.
 */
export function useFallbackServices({
  range,
  signal,
  labels,
  datasourceChoices,
  search,
}: UseFallbackServicesOptions): FallbackServicesState {
  const choicesKey = JSON.stringify(datasourceChoices);
  const labelsKey = JSON.stringify(labels);
  const { startMs, endMs } = range;

  const discovered = useAsync(
    () => discoverAll(JSON.parse(choicesKey), JSON.parse(labelsKey), { startMs, endMs }),
    [choicesKey, labelsKey, startMs, endMs]
  );

  return useMemo((): FallbackServicesState => {
    if (discovered.loading) {
      return { status: 'loading' };
    }
    if (discovered.error || discovered.value === undefined) {
      return { status: 'error', message: discovered.error?.message ?? '' };
    }
    const { uids, answers } = discovered.value;
    const own = answers[signal];
    if (own === undefined) {
      return { status: 'ready', services: [], matching: 0, capped: false, notes: { [signal]: 'no-data-source' } };
    }
    if (own.status === 'error') {
      return { status: 'error', message: own.message };
    }

    const listed = own.values.slice(0, MAX_VALUES);
    const needle = search.trim().toLowerCase();
    const matching = needle === '' ? listed : listed.filter((value) => value.toLowerCase().includes(needle));

    const used: Record<Signal, string> = JSON.parse(labelsKey);
    const valuesBySignal: Partial<Record<Signal, readonly string[]>> = {};
    const notes: Partial<Record<Signal, OtherSignalNote>> = {};
    for (const one of SIGNALS) {
      if (one === signal) {
        continue;
      }
      const answer = answers[one];
      if (answer === undefined) {
        notes[one] = 'no-data-source';
      } else if (answer.status === 'error') {
        notes[one] = 'error';
      } else {
        valuesBySignal[one] = answer.values;
        if (answer.values.length === 0) {
          notes[one] = 'no-values';
        }
      }
    }

    const services = matching.slice(0, SERVICES_SHOWN).flatMap((value): FallbackService[] => {
      const translation = translateServiceLabel({ signal, label: used[signal], value }, valuesBySignal, used);
      return translation
        ? [
            {
              value,
              name: translation.service,
              namespace: translation.namespace,
              targets: buildFallbackTargets({ translation, datasourceUids: uids }),
            },
          ]
        : [];
    });

    return { status: 'ready', services, matching: matching.length, capped: own.values.length > MAX_VALUES, notes };
  }, [discovered.loading, discovered.value, discovered.error, signal, search, labelsKey]);
}
