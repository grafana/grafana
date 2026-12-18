import { useState } from 'react';

import { t } from '@grafana/i18n';
import { DataSourcePicker } from '@grafana/runtime';
import { Button, Field, Modal, Stack } from '@grafana/ui';
import { useQueryParams } from 'app/core/hooks/useQueryParams';

import { chosenDataSources, dataSourceParam, SIGNALS, SIGNAL_TYPES, signalLabels, type Signal } from './dataSources';

/**
 * The page title with the button that opens the data source picker beside it. Each service names its own data
 * sources through the Knowledge Graph, so a picker starts empty until the user picks one.
 */
export function renderDrilldownTitle(title: string) {
  return (
    <>
      <h1>{title}</h1>
      <DataSourcesButton />
    </>
  );
}

export function DataSourcesButton() {
  const [open, setOpen] = useState(false);

  return (
    <>
      <Button icon="database" size="sm" variant="secondary" fill="outline" onClick={() => setOpen(true)}>
        {t('drilldown.datasources.button', 'Data sources')}
      </Button>
      {open && <DataSourcesModal onDismiss={() => setOpen(false)} />}
    </>
  );
}

// The modal holds what the user picks until Apply, so a change reloads the page once and not once per picker. A
// choice of null clears the signal back to the data source its Knowledge Graph config names.
function DataSourcesModal({ onDismiss }: { onDismiss: () => void }) {
  const [queryParams, updateQueryParams] = useQueryParams();
  const labels = signalLabels();
  const saved = chosenDataSources(queryParams);
  const [picked, setPicked] = useState<Partial<Record<Signal, string | null>>>({});

  const changed = SIGNALS.filter(
    (signal) => picked[signal] !== undefined && (picked[signal] ?? undefined) !== saved[signal]
  );

  const apply = () => {
    updateQueryParams(Object.fromEntries(changed.map((signal) => [dataSourceParam(signal), picked[signal]])));
    onDismiss();
  };

  return (
    <Modal isOpen title={t('drilldown.datasources.modal-title', 'Data sources')} onDismiss={onDismiss}>
      <Stack direction="column" gap={2}>
        {SIGNALS.map((signal) => {
          const inputId = `drilldown-data-source-${signal}`;
          const chosen = picked[signal] !== undefined ? picked[signal] : (saved[signal] ?? null);
          return (
            <Field key={signal} label={labels[signal]} htmlFor={inputId} noMargin>
              <DataSourcePicker
                inputId={inputId}
                type={SIGNAL_TYPES[signal]}
                current={chosen}
                noDefault
                placeholder={t('drilldown.datasources.placeholder', 'Set by the Knowledge Graph for each service')}
                onChange={(dataSource) => setPicked((previous) => ({ ...previous, [signal]: dataSource.uid }))}
                onClear={() => setPicked((previous) => ({ ...previous, [signal]: null }))}
              />
            </Field>
          );
        })}
      </Stack>
      <Modal.ButtonRow>
        <Button variant="secondary" fill="outline" onClick={onDismiss}>
          {t('common.cancel', 'Cancel')}
        </Button>
        <Button disabled={changed.length === 0} onClick={apply}>
          {t('common.apply', 'Apply')}
        </Button>
      </Modal.ButtonRow>
    </Modal>
  );
}
