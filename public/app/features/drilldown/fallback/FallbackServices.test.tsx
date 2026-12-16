import { act, render, screen, waitFor } from 'test/test-utils';

import { type DataSourceInstanceSettings } from '@grafana/data';
import { DataSourcePicker, getDataSourceInstanceList, locationService } from '@grafana/runtime';
import { Combobox } from '@grafana/ui';

import { ServiceCard } from '../services/ServiceCard';

import { FallbackServices } from './FallbackServices';
import { discoverLabels } from './discoverLabels';
import { type FallbackServicesState, resolveDatasourceUids, useFallbackServices } from './useFallbackServices';

jest.mock('@grafana/runtime', () => ({
  ...jest.requireActual('@grafana/runtime'),
  DataSourcePicker: jest.fn(),
  getDataSourceInstanceList: jest.fn(),
}));
jest.mock('./useFallbackServices', () => ({
  ...jest.requireActual('./useFallbackServices'),
  useFallbackServices: jest.fn(),
  resolveDatasourceUids: jest.fn(),
}));
jest.mock('./discoverLabels', () => ({ discoverLabels: jest.fn() }));
jest.mock('@grafana/ui', () => {
  const actual = jest.requireActual('@grafana/ui');
  return { ...actual, Combobox: jest.fn(actual.Combobox) };
});
jest.mock('../services/ServiceCard', () => ({
  ServiceCard: jest.fn(({ name, scope }: { name: string; scope?: string }) => (
    <div data-testid="card">{scope ? `${name} in ${scope}` : name}</div>
  )),
}));

const pickerMock = jest.mocked(DataSourcePicker);
const hookMock = jest.mocked(useFallbackServices);
const cardMock = jest.mocked(ServiceCard);
const comboboxMock = jest.mocked(Combobox);
const uidsMock = jest.mocked(resolveDatasourceUids);
const orgDefaults = { metrics: 'prom-1', logs: 'loki-1', traces: 'tempo-1', profiles: 'pyro-1' };
const labelsMock = jest.mocked(discoverLabels);
const listMock = jest.mocked(getDataSourceInstanceList);
const partial = jest.spyOn(locationService, 'partial').mockImplementation(() => {});

const range = { startMs: 1_700_000_040_000, endMs: 1_700_003_640_000 };
const targets = {
  trace: { status: 'not-configured' },
  metric: { status: 'not-configured' },
  log: { status: 'not-configured' },
  profile: { status: 'not-configured' },
} as const;

const ready = (
  overrides: Partial<Extract<FallbackServicesState, { status: 'ready' }>> = {}
): FallbackServicesState => ({
  status: 'ready',
  services: [
    { value: 'assistant/assistant-admin', name: 'assistant-admin', namespace: 'assistant', targets },
    { value: 'agento11y', name: 'agento11y', targets },
  ],
  matching: 2,
  capped: false,
  notes: {},
  ...overrides,
});

// The data source each signal reads resolves after the first render, so the render waits for it.
async function renderServices(state: FallbackServicesState = ready(), search = '', openSettings = false) {
  hookMock.mockReturnValue(state);
  const result = render(<FallbackServices range={range} />, {
    historyOptions: { initialEntries: [`/drilldown${search}`] },
  });
  await act(async () => {});
  if (openSettings) {
    await result.user.click(screen.getByRole('button', { name: 'Change' }));
  }
  return result;
}

beforeEach(() => {
  partial.mockClear();
  hookMock.mockReset();
  cardMock.mockClear();
  uidsMock.mockReset().mockImplementation(async (choices) => ({ ...orgDefaults, ...choices }));
  listMock.mockReset().mockResolvedValue([{ uid: 'prom-1', name: 'mimir-ops-03', type: 'prometheus' }] as never);
  labelsMock.mockReset().mockResolvedValue({ status: 'ok', labels: ['app', 'job', 'zone'] });
  pickerMock.mockReset();
  pickerMock.mockImplementation(({ inputId, type, current, onChange }) => (
    <div
      data-testid={`picker-${inputId}`}
      data-type={JSON.stringify(type)}
      data-current={typeof current === 'string' ? current : JSON.stringify(current)}
    >
      <button onClick={() => onChange({ uid: 'chosen-uid' } as DataSourceInstanceSettings)}>choose</button>
    </div>
  ));
});

describe('FallbackServices', () => {
  it('lists services from metrics by their job when the URL says nothing, on the default data source of the type', async () => {
    await renderServices(undefined, '', true);

    expect(screen.getByRole('heading', { name: 'Your services' })).toBeInTheDocument();
    expect(screen.getByRole('radio', { name: 'Metrics' })).toBeChecked();
    expect(screen.getByTestId('picker-drilldown-discover-metrics').dataset.type).toBe('["prometheus"]');
    await waitFor(() => expect(screen.getByTestId('picker-drilldown-discover-metrics').dataset.current).toBe('prom-1'));
    expect(pickerMock).toHaveBeenLastCalledWith(expect.objectContaining({ noDefault: true }), undefined);
    expect(screen.getByRole('combobox', { name: 'Label that holds the service name in Metrics' })).toHaveValue('job');
    expect(hookMock).toHaveBeenCalledWith({
      range,
      signal: 'metrics',
      labels: { metrics: 'job', logs: 'service_name', traces: 'resource.service.name', profiles: 'service_name' },
      datasourceChoices: {},
      search: '',
      alertmanagerUid: 'grafana',
    });
  });

  it('keeps the settings closed, and says where the services come from, until Change is pressed', async () => {
    const { user } = await renderServices();

    expect(screen.getByText('From Metrics · mimir-ops-03 · label job')).toBeInTheDocument();
    expect(screen.queryByRole('radio', { name: 'Metrics' })).not.toBeInTheDocument();
    expect(screen.queryByTestId('picker-drilldown-discover-metrics')).not.toBeInTheDocument();

    await user.click(screen.getByRole('button', { name: 'Change' }));

    expect(screen.getByRole('radio', { name: 'Metrics' })).toBeChecked();
    expect(screen.getByRole('button', { name: 'Change' })).toHaveAttribute('aria-expanded', 'true');
  });

  it('marks the closed settings when a label gave no values or could not be read, and not for an unset signal', async () => {
    const { unmount } = await renderServices(ready({ notes: { logs: 'no-values' } }));
    expect(screen.getByText('Some labels need a look')).toBeInTheDocument();
    unmount();

    const { unmount: unmountError } = await renderServices(ready({ notes: { traces: 'error' } }));
    expect(screen.getByText('Some labels need a look')).toBeInTheDocument();
    unmountError();

    await renderServices(ready({ notes: { logs: 'no-data-source' } }));
    expect(screen.queryByText('Some labels need a look')).not.toBeInTheDocument();
  });

  it('keeps the settings open, with no Change button, while the signal has no data source', async () => {
    uidsMock.mockResolvedValue({ logs: 'loki-1' });
    await renderServices(ready({ services: [], matching: 0, notes: { metrics: 'no-data-source' } }));

    expect(screen.getByText('From Metrics: no data source selected')).toBeInTheDocument();
    expect(screen.getByRole('radio', { name: 'Metrics' })).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Change' })).not.toBeInTheDocument();
  });

  it('counts the matches with a plus when the data source held more than were read', async () => {
    await renderServices(ready({ capped: true, matching: 10_000 }));

    expect(screen.getByText('Showing 2 of 10,000+ services')).toBeInTheDocument();
  });

  it('orders the services by the alerts of the Alertmanager the URL names', async () => {
    await renderServices(ready(), '?var-alerts-source=am-uid');

    expect(hookMock).toHaveBeenCalledWith(expect.objectContaining({ alertmanagerUid: 'am-uid' }));
  });

  it('reads the signal, the labels and the data source from the URL', async () => {
    await renderServices(
      ready(),
      '?var-discover-signal=logs&var-discover-label=app&var-label-traces=span.service_name&var-ds-logs=loki-9',
      true
    );

    expect(screen.getByRole('radio', { name: 'Logs' })).toBeChecked();
    await waitFor(() => expect(screen.getByTestId('picker-drilldown-discover-logs').dataset.current).toBe('loki-9'));
    expect(screen.getByRole('combobox', { name: 'Label that holds the service name in Logs' })).toHaveValue('app');
    expect(screen.getByRole('combobox', { name: 'Label that holds the service name in Traces' })).toHaveValue(
      'span.service_name'
    );
    expect(hookMock).toHaveBeenCalledWith(
      expect.objectContaining({
        signal: 'logs',
        labels: expect.objectContaining({ logs: 'app', traces: 'span.service_name' }),
        datasourceChoices: { logs: 'loki-9' },
      })
    );
  });

  it('shows a label picker for each of the other signals, and none for the signal chosen twice', async () => {
    await renderServices(undefined, '', true);

    for (const name of ['Logs', 'Traces', 'Profiles']) {
      expect(
        screen.getByRole('combobox', { name: `Label that holds the service name in ${name}` })
      ).toBeInTheDocument();
    }
    expect(screen.getAllByRole('combobox', { name: 'Label that holds the service name in Metrics' })).toHaveLength(1);
  });

  it('changes the signal in the URL and clears the label chosen for the old one', async () => {
    const { user } = await renderServices(undefined, '', true);

    await user.click(screen.getByRole('radio', { name: 'Logs' }));

    expect(partial.mock.calls[0][0]).toEqual({ 'var-discover-signal': 'logs', 'var-discover-label': null });
  });

  it('writes the data source picked into the variable of the signal', async () => {
    const { user } = await renderServices(undefined, '', true);

    await user.click(screen.getByRole('button', { name: 'choose' }));

    expect(partial.mock.calls[0][0]).toEqual({ 'var-ds-metrics': 'chosen-uid' });
  });

  it('gives the text typed in the filter to the services', async () => {
    const { user } = await renderServices();

    await user.type(screen.getByRole('textbox', { name: 'Filter the services' }), 'bank');

    expect(hookMock).toHaveBeenLastCalledWith(expect.objectContaining({ search: 'bank' }));
  });

  it('shows a card for each service, with its namespace, and how many of the matches are shown', async () => {
    await renderServices();

    expect(screen.getAllByTestId('card').map((card) => card.textContent)).toEqual([
      'assistant-admin in assistant',
      'agento11y',
    ]);
    expect(screen.getByText('Showing 2 of 2 services')).toBeInTheDocument();
    expect(cardMock.mock.calls[0][0]).toMatchObject({ name: 'assistant-admin', scope: 'assistant', range });
  });

  it('says so when the data source holds more values than are read', async () => {
    await renderServices(ready({ capped: true }));

    expect(screen.getByText('The data source holds more values than are listed')).toBeInTheDocument();
    expect(screen.getByText('Only the first 10,000 values are read.')).toBeInTheDocument();
  });

  it('says why a label of another signal could not be used, beside its picker', async () => {
    await renderServices(
      ready({ notes: { logs: 'no-values', traces: 'error', profiles: 'no-data-source' } }),
      '',
      true
    );

    expect(screen.getByText('This label has no values here')).toBeInTheDocument();
    expect(screen.getByText('Could not read the values')).toBeInTheDocument();
    expect(screen.getByText('No data source selected')).toBeInTheDocument();
  });

  it('leaves the picker empty and asks for a data source when the signal has none', async () => {
    uidsMock.mockResolvedValue({ logs: 'loki-1' });
    await renderServices(ready({ services: [], matching: 0, notes: { metrics: 'no-data-source' } }));

    expect(
      screen.getByText('Select a data source to list its services. This stack has no default data source of this type.')
    ).toBeInTheDocument();
    expect(screen.queryByText('No service matches in this data source and label.')).not.toBeInTheDocument();
    await waitFor(() => expect(pickerMock).toHaveBeenCalled());
    expect(screen.getByTestId('picker-drilldown-discover-metrics').dataset.current).toBe('null');
    expect(pickerMock).toHaveBeenLastCalledWith(
      expect.objectContaining({ current: null, noDefault: true, placeholder: 'Select a data source' }),
      undefined
    );
  });

  it('says when no service matches', async () => {
    await renderServices(ready({ services: [], matching: 0 }));

    expect(screen.getByText('No service matches in this data source and label.')).toBeInTheDocument();
    expect(screen.queryByTestId('card')).not.toBeInTheDocument();
  });

  it('shows a loading line, and an error with its message, and keeps the pickers', async () => {
    const { unmount } = await renderServices({ status: 'loading' }, '', true);
    expect(screen.getByText('Loading services')).toBeInTheDocument();
    expect(screen.getByTestId('picker-drilldown-discover-metrics')).toBeInTheDocument();
    unmount();

    await renderServices({ status: 'error', message: 'prom down' }, '', true);
    expect(screen.getByText('Could not load the services')).toBeInTheDocument();
    expect(screen.getByText('prom down')).toBeInTheDocument();
    expect(screen.getByTestId('picker-drilldown-discover-metrics')).toBeInTheDocument();
  });

  describe('the label picker', () => {
    // The options of a picker are a function of the typed text, which the real Combobox calls when its menu opens. Its
    // menu is virtualized and draws nothing in jsdom, so the function is called as the Combobox would.
    const optionsOf = (name: string) => {
      const props = comboboxMock.mock.calls
        .map(([one]) => one)
        .reverse()
        .find((one) => one['aria-label'] === `Label that holds the service name in ${name}`);
      if (typeof props?.options !== 'function') {
        throw new Error(`no options function for ${name}`);
      }
      return props.options;
    };

    it('offers the labels the data source has first, and says the others are not in it', async () => {
      await renderServices(undefined, '', true);

      await expect(optionsOf('Metrics')('')).resolves.toEqual([
        { value: 'job' },
        { value: 'service', description: 'Not in this data source' },
        { value: 'service_name', description: 'Not in this data source' },
      ]);
      expect(labelsMock).toHaveBeenCalledWith(
        expect.objectContaining({ signal: 'metrics', datasourceUid: 'prom-1', range })
      );
    });

    it('offers the label names of the data source that contain what is typed', async () => {
      await renderServices(undefined, '', true);

      await expect(optionsOf('Metrics')('zon')).resolves.toEqual([{ value: 'zone' }]);
    });

    it('reads the names of each data source from the data source of its own signal', async () => {
      await renderServices(undefined, '', true);

      await optionsOf('Logs')('');

      expect(labelsMock).toHaveBeenCalledWith(expect.objectContaining({ signal: 'logs', datasourceUid: 'loki-1' }));
    });

    it('reads the names of a data source once, however often the picker is opened', async () => {
      await renderServices(undefined, '', true);
      const options = optionsOf('Metrics');

      await options('');
      await options('job');

      expect(labelsMock).toHaveBeenCalledTimes(1);
    });

    it('still offers the labels of the table when the names could not be read, or the signal has no data source', async () => {
      labelsMock.mockResolvedValue({ status: 'error', message: 'down' });
      uidsMock.mockResolvedValue({});
      await renderServices();

      await expect(optionsOf('Metrics')('')).resolves.toEqual([
        { value: 'job' },
        { value: 'service' },
        { value: 'service_name' },
      ]);
      expect(labelsMock).not.toHaveBeenCalled();
    });

    it('reads nothing until the picker is opened', async () => {
      await renderServices(undefined, '', true);

      expect(labelsMock).not.toHaveBeenCalled();
    });
  });
});
