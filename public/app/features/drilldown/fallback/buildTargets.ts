import { t } from '@grafana/i18n';

import { type Signal } from '../datasources/dataSources';
import { type SignalTarget } from '../telemetry/resolveSignalTargets';
import { type ServiceTargets } from '../telemetry/useSignalTargets';

import { type Translation } from './labelMap';

export interface FallbackTargetsInput {
  /** How the service is found in each signal, from `translateServiceLabel`. */
  translation: Translation;
  /** The data source each signal reads. A signal with none has no data source to read, so it is not configured. */
  datasourceUids: Partial<Record<Signal, string>>;
}

/**
 * The targets of a service found by a label in a data source, in the shape the Knowledge Graph targets have, so the
 * service panels and their links read them the same way. The selector is the one label the service was matched by, with
 * none of the Knowledge Graph's scope filters, because there is no entity to take them from.
 *
 * A signal whose data source holds a value for the service selects that value. When the values were not available, or
 * the data source holds none, it selects the service name as it is, which finds that exact value or nothing, and the
 * panel then says which selector found nothing. A signal that several values fit is unknown, with the values named,
 * because choosing one would show another service's data.
 */
export function buildFallbackTargets({ translation, datasourceUids }: FallbackTargetsInput): ServiceTargets {
  const targetFor = (signal: Signal): SignalTarget => {
    const datasourceUid = datasourceUids[signal];
    if (datasourceUid === undefined) {
      return { status: 'not-configured' };
    }
    const found = translation.filters[signal];
    switch (found.status) {
      case 'found':
      case 'unchecked':
        return { status: 'resolved', datasourceUid, filters: [found.filter] };
      case 'not-found':
        return {
          status: 'resolved',
          datasourceUid,
          filters: [{ key: found.label, value: translation.service, operator: '=', kind: 'label' }],
        };
      case 'ambiguous':
        return {
          status: 'unknown',
          message: t('drilldown.fallback.ambiguous', 'Several services match: {{values}}', {
            values: found.values.join(', '),
            interpolation: { escapeValue: false },
          }),
        };
    }
  };

  return {
    log: targetFor('logs'),
    trace: targetFor('traces'),
    profile: targetFor('profiles'),
    metric: targetFor('metrics'),
  };
}
