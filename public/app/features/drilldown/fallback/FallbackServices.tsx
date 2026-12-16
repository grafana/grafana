import { useCallback, useMemo, useState } from 'react';
import { useAsync } from 'react-use';

import { t, Trans } from '@grafana/i18n';
import { DataSourcePicker, getDataSourceInstanceList } from '@grafana/runtime';
import {
  Alert,
  Badge,
  Button,
  Combobox,
  Icon,
  Input,
  LoadingPlaceholder,
  RadioButtonGroup,
  Stack,
  Text,
} from '@grafana/ui';
import { useQueryParams } from 'app/core/hooks/useQueryParams';

import {
  type DataSourceChoices,
  dataSourceParam,
  SIGNAL_TYPES,
  SIGNALS,
  signalLabels,
  type Signal,
} from '../datasources/dataSources';
import { useDataSourceChoices } from '../datasources/useDataSourceChoices';
import { type PanelRange } from '../panels/panelClient';
import { ServiceCard } from '../services/ServiceCard';

import { discoverLabels } from './discoverLabels';
import {
  alertsSource,
  DISCOVER_LABEL_PARAM,
  DISCOVER_SIGNAL_PARAM,
  fallbackChoices,
  labelParam,
} from './fallbackParams';
import { labelOptions } from './labelOptions';
import { MAX_VALUES, type OtherSignalNote, resolveDatasourceUids, useFallbackServices } from './useFallbackServices';

export interface FallbackServicesProps {
  range: PanelRange;
}

function noteText(note: OtherSignalNote): string {
  switch (note) {
    case 'no-data-source':
      return t('drilldown.fallback.note-no-data-source', 'No data source selected');
    case 'error':
      return t('drilldown.fallback.note-error', 'Could not read the values');
    case 'no-values':
      return t('drilldown.fallback.note-no-values', 'This label has no values here');
  }
}

// The label names of the data source a signal reads, read once when the picker is first opened. Names that could not be
// read are `undefined`, and the picker then offers the labels of its table without saying which exist.
function useLabelNames(signal: Signal, datasourceChoices: DataSourceChoices, range: PanelRange) {
  const choicesKey = JSON.stringify(datasourceChoices);
  const { startMs, endMs } = range;

  return useMemo(() => {
    let names: Promise<string[] | undefined> | undefined;
    const read = async () => {
      const datasourceUid = (await resolveDatasourceUids(JSON.parse(choicesKey)))[signal];
      if (datasourceUid === undefined) {
        return undefined;
      }
      const found = await discoverLabels({ signal, datasourceUid, range: { startMs, endMs } });
      return found.status === 'ok' ? found.labels : undefined;
    };
    return () => (names ??= read());
  }, [signal, choicesKey, startMs, endMs]);
}

// The name of the data source a signal reads, for the line that says where the services come from. The uid stands in
// until the list answers, or when the data source is not in it.
function useDataSourceName(signal: Signal, uid: string | undefined): string | undefined {
  const listed = useAsync(
    async () => (uid === undefined ? undefined : await getDataSourceInstanceList({ type: SIGNAL_TYPES[signal][0] })),
    [signal, uid]
  );
  return listed.value?.find((item) => item.uid === uid)?.name;
}

function LabelPicker({
  signal,
  label,
  datasourceChoices,
  range,
  onChange,
  ariaLabel,
}: {
  signal: Signal;
  label: string;
  datasourceChoices: DataSourceChoices;
  range: PanelRange;
  onChange: (label: string) => void;
  ariaLabel: string;
}) {
  const readNames = useLabelNames(signal, datasourceChoices, range);
  const absent = t('drilldown.fallback.label-absent', 'Not in this data source');
  const options = useCallback(
    async (input: string) => labelOptions(signal, await readNames(), input, absent),
    [signal, readNames, absent]
  );

  return (
    <Combobox
      aria-label={ariaLabel}
      width={30}
      createCustomValue
      value={label}
      options={options}
      onChange={(option) => onChange(option.value)}
    />
  );
}

/**
 * The services section when there is no Knowledge Graph: the user picks a data source and the label that holds the
 * service name in it, and the page lists the services the data source holds. Each shown service is matched against
 * every other data source, by the label chosen for it, so the same panels as the Knowledge Graph's show it.
 */
export function FallbackServices({ range }: FallbackServicesProps) {
  const [query, updateQuery] = useQueryParams();
  const datasourceChoices = useDataSourceChoices();
  const [search, setSearch] = useState('');
  const { signal, labels } = fallbackChoices(query);
  const names = signalLabels();
  const state = useFallbackServices({
    range,
    signal,
    labels,
    datasourceChoices,
    search,
    alertmanagerUid: alertsSource(query),
  });
  const choicesKey = JSON.stringify(datasourceChoices);
  // The data source the signal reads: the one chosen, else the org default. None leaves the picker empty.
  const reading = useAsync(() => resolveDatasourceUids(JSON.parse(choicesKey)), [choicesKey]);
  const others = SIGNALS.filter((one) => one !== signal);

  const readingUid = reading.value?.[signal];
  const dataSourceName = useDataSourceName(signal, readingUid);
  // With no data source for the signal the settings are what the user needs, so they stay open.
  const needsDataSource = !reading.loading && readingUid === undefined;
  const [opened, setOpened] = useState(false);
  const open = opened || needsDataSource;
  // A data source with no signal chosen yet is not a problem, so only labels that gave nothing are marked.
  const problems =
    state.status === 'ready' && Object.values(state.notes).some((note) => note === 'error' || note === 'no-values');

  return (
    <section>
      <Stack direction="column" gap={2}>
        <Stack direction="row" alignItems="center" gap={2} wrap="wrap">
          <Text element="h2" variant="h3">
            <Trans i18nKey="drilldown.services.title">Your services</Trans>
          </Text>
          <Input
            prefix={<Icon name="search" />}
            value={search}
            width={32}
            aria-label={t('drilldown.fallback.search-label', 'Filter the services')}
            placeholder={t('drilldown.fallback.search-placeholder', 'Filter the services')}
            onChange={(event) => setSearch(event.currentTarget.value)}
          />
        </Stack>

        <Stack direction="row" alignItems="center" gap={1} wrap="wrap">
          <Text variant="bodySmall" color="secondary">
            {readingUid === undefined
              ? t('drilldown.fallback.summary-none', 'From {{signal}}: no data source selected', {
                  signal: names[signal],
                })
              : t('drilldown.fallback.summary', 'From {{signal}} · {{dataSource}} · label {{label}}', {
                  signal: names[signal],
                  dataSource: dataSourceName ?? readingUid,
                  label: labels[signal],
                })}
          </Text>
          {!needsDataSource && (
            <Button
              variant="secondary"
              fill="text"
              size="sm"
              icon={open ? 'angle-up' : 'angle-down'}
              aria-expanded={open}
              onClick={() => setOpened(!open)}
            >
              <Trans i18nKey="drilldown.fallback.change">Change</Trans>
            </Button>
          )}
          {problems && !open && (
            <Badge
              color="orange"
              icon="exclamation-triangle"
              text={t('drilldown.fallback.problems', 'Some labels need a look')}
            />
          )}
        </Stack>

        {open && (
          <Stack direction="column" gap={2}>
            <Stack direction="row" alignItems="center" gap={1} wrap="wrap">
              <Text>
                <Trans i18nKey="drilldown.fallback.discover-from">Discover services from</Trans>
              </Text>
              <RadioButtonGroup
                aria-label={t('drilldown.fallback.signal-label', 'Signal to discover services from')}
                options={SIGNALS.map((one) => ({ label: names[one], value: one }))}
                value={signal}
                onChange={(next) => updateQuery({ [DISCOVER_SIGNAL_PARAM]: next, [DISCOVER_LABEL_PARAM]: null })}
              />
              <DataSourcePicker
                inputId={`drilldown-discover-${signal}`}
                type={SIGNAL_TYPES[signal]}
                current={readingUid ?? null}
                noDefault
                placeholder={t('drilldown.fallback.select-data-source', 'Select a data source')}
                onChange={(dataSource) => updateQuery({ [dataSourceParam(signal)]: dataSource.uid })}
              />
              <Text>
                <Trans i18nKey="drilldown.fallback.with-label">with the label</Trans>
              </Text>
              <LabelPicker
                signal={signal}
                label={labels[signal]}
                datasourceChoices={datasourceChoices}
                range={range}
                ariaLabel={t('drilldown.fallback.label-aria', 'Label that holds the service name in {{signal}}', {
                  signal: names[signal],
                })}
                onChange={(next) => updateQuery({ [DISCOVER_LABEL_PARAM]: next })}
              />
            </Stack>

            <Stack direction="column" gap={1}>
              <Text variant="bodySmall" color="secondary">
                <Trans i18nKey="drilldown.fallback.other-labels">
                  Labels that hold the service name in the other data sources
                </Trans>
              </Text>
              {others.map((one) => (
                <Stack key={one} direction="row" alignItems="center" gap={1} wrap="wrap">
                  <Text>{names[one]}</Text>
                  <LabelPicker
                    signal={one}
                    label={labels[one]}
                    datasourceChoices={datasourceChoices}
                    range={range}
                    ariaLabel={t('drilldown.fallback.label-aria', 'Label that holds the service name in {{signal}}', {
                      signal: names[one],
                    })}
                    onChange={(next) => updateQuery({ [labelParam(one)]: next })}
                  />
                  {state.status === 'ready' && state.notes[one] && (
                    <Text variant="bodySmall" color="warning">
                      {noteText(state.notes[one])}
                    </Text>
                  )}
                </Stack>
              ))}
            </Stack>
          </Stack>
        )}

        <Body state={state} range={range} signal={signal} />
      </Stack>
    </section>
  );
}

function Body({
  state,
  range,
  signal,
}: {
  state: ReturnType<typeof useFallbackServices>;
  range: PanelRange;
  signal: Signal;
}) {
  if (state.status === 'loading') {
    return <LoadingPlaceholder text={t('drilldown.fallback.loading', 'Loading services')} />;
  }
  if (state.status === 'error') {
    return (
      <Alert severity="error" title={t('drilldown.fallback.error-title', 'Could not load the services')}>
        {state.message}
      </Alert>
    );
  }

  return (
    <Stack direction="column" gap={2}>
      {state.capped && (
        <Alert
          severity="info"
          title={t('drilldown.fallback.capped', 'The data source holds more values than are listed')}
        >
          <Trans i18nKey="drilldown.fallback.capped-detail" values={{ max: MAX_VALUES.toLocaleString() }}>
            Only the first {{ max: MAX_VALUES.toLocaleString() }} values are read.
          </Trans>
        </Alert>
      )}
      {state.notes[signal] === 'no-data-source' ? (
        <Text color="secondary">
          <Trans i18nKey="drilldown.fallback.pick-data-source">
            Select a data source to list its services. This stack has no default data source of this type.
          </Trans>
        </Text>
      ) : state.services.length === 0 ? (
        <Text color="secondary">
          <Trans i18nKey="drilldown.fallback.empty">No service matches in this data source and label.</Trans>
        </Text>
      ) : (
        <>
          <Text variant="bodySmall" color="secondary">
            {state.capped
              ? t('drilldown.fallback.showing-capped', 'Showing {{shown}} of {{matching}}+ services', {
                  shown: state.services.length,
                  matching: state.matching.toLocaleString(),
                })
              : t('drilldown.fallback.showing', 'Showing {{shown}} of {{matching}} services', {
                  shown: state.services.length,
                  matching: state.matching.toLocaleString(),
                })}
          </Text>
          {state.services.map((service) => (
            <ServiceCard
              key={service.value}
              name={service.name}
              scope={service.namespace}
              targets={service.targets}
              range={range}
            />
          ))}
        </>
      )}
    </Stack>
  );
}
