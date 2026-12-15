import { render, screen } from 'test/test-utils';

import { type DataSourceInstanceSettings } from '@grafana/data';
import { DataSourcePicker, locationService } from '@grafana/runtime';

import { ServiceCard } from '../services/ServiceCard';

import { FallbackServices } from './FallbackServices';
import { type FallbackServicesState, useFallbackServices } from './useFallbackServices';

jest.mock('@grafana/runtime', () => ({
  ...jest.requireActual('@grafana/runtime'),
  DataSourcePicker: jest.fn(),
}));
jest.mock('./useFallbackServices', () => ({
  ...jest.requireActual('./useFallbackServices'),
  useFallbackServices: jest.fn(),
}));
jest.mock('../services/ServiceCard', () => ({
  ServiceCard: jest.fn(({ name, scope }: { name: string; scope?: string }) => (
    <div data-testid="card">{scope ? `${name} in ${scope}` : name}</div>
  )),
}));

const pickerMock = jest.mocked(DataSourcePicker);
const hookMock = jest.mocked(useFallbackServices);
const cardMock = jest.mocked(ServiceCard);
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

function renderServices(state: FallbackServicesState = ready(), search = '') {
  hookMock.mockReturnValue(state);
  return render(<FallbackServices range={range} />, { historyOptions: { initialEntries: [`/drilldown${search}`] } });
}

beforeEach(() => {
  partial.mockClear();
  hookMock.mockReset();
  cardMock.mockClear();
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
  it('lists services from metrics by their job when the URL says nothing, on the default data source of the type', () => {
    renderServices();

    expect(screen.getByRole('heading', { name: 'Your services' })).toBeInTheDocument();
    expect(screen.getByRole('radio', { name: 'Metrics' })).toBeChecked();
    expect(screen.getByTestId('picker-drilldown-discover-metrics').dataset.type).toBe('["prometheus"]');
    expect(screen.getByTestId('picker-drilldown-discover-metrics').dataset.current).toBe('{"type":"prometheus"}');
    expect(screen.getByRole('combobox', { name: 'Label that holds the service name in Metrics' })).toHaveValue('job');
    expect(hookMock).toHaveBeenCalledWith({
      range,
      signal: 'metrics',
      labels: { metrics: 'job', logs: 'service_name', traces: 'resource.service.name', profiles: 'service_name' },
      datasourceChoices: {},
      search: '',
    });
  });

  it('reads the signal, the labels and the data source from the URL', () => {
    renderServices(
      ready(),
      '?var-discover-signal=logs&var-discover-label=app&var-label-traces=span.service_name&var-ds-logs=loki-9'
    );

    expect(screen.getByRole('radio', { name: 'Logs' })).toBeChecked();
    expect(screen.getByTestId('picker-drilldown-discover-logs').dataset.current).toBe('loki-9');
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

  it('shows a label picker for each of the other signals, and none for the signal chosen twice', () => {
    renderServices();

    for (const name of ['Logs', 'Traces', 'Profiles']) {
      expect(
        screen.getByRole('combobox', { name: `Label that holds the service name in ${name}` })
      ).toBeInTheDocument();
    }
    expect(screen.getAllByRole('combobox', { name: 'Label that holds the service name in Metrics' })).toHaveLength(1);
  });

  it('changes the signal in the URL and clears the label chosen for the old one', async () => {
    const { user } = renderServices();

    await user.click(screen.getByRole('radio', { name: 'Logs' }));

    expect(partial.mock.calls[0][0]).toEqual({ 'var-discover-signal': 'logs', 'var-discover-label': null });
  });

  it('writes the data source picked into the variable of the signal', async () => {
    const { user } = renderServices();

    await user.click(screen.getByRole('button', { name: 'choose' }));

    expect(partial.mock.calls[0][0]).toEqual({ 'var-ds-metrics': 'chosen-uid' });
  });

  it('gives the text typed in the filter to the services', async () => {
    const { user } = renderServices();

    await user.type(screen.getByRole('textbox', { name: 'Filter the services' }), 'bank');

    expect(hookMock).toHaveBeenLastCalledWith(expect.objectContaining({ search: 'bank' }));
  });

  it('shows a card for each service, with its namespace, and how many of the matches are shown', () => {
    renderServices();

    expect(screen.getAllByTestId('card').map((card) => card.textContent)).toEqual([
      'assistant-admin in assistant',
      'agento11y',
    ]);
    expect(screen.getByText('Showing 2 of 2 services')).toBeInTheDocument();
    expect(cardMock.mock.calls[0][0]).toMatchObject({ name: 'assistant-admin', scope: 'assistant', range });
  });

  it('says so when the data source holds more values than are read', () => {
    renderServices(ready({ capped: true }));

    expect(screen.getByText('The data source holds more values than are listed')).toBeInTheDocument();
    expect(screen.getByText('Only the first 10,000 values are read.')).toBeInTheDocument();
  });

  it('says why a label of another signal could not be used, beside its picker', () => {
    renderServices(ready({ notes: { logs: 'no-values', traces: 'error', profiles: 'no-data-source' } }));

    expect(screen.getByText('This label has no values here')).toBeInTheDocument();
    expect(screen.getByText('Could not read the values')).toBeInTheDocument();
    expect(screen.getByText('No data source of this type')).toBeInTheDocument();
  });

  it('says when no service matches', () => {
    renderServices(ready({ services: [], matching: 0 }));

    expect(screen.getByText('No service matches in this data source and label.')).toBeInTheDocument();
    expect(screen.queryByTestId('card')).not.toBeInTheDocument();
  });

  it('shows a loading line, and an error with its message, and keeps the pickers', () => {
    const { unmount } = renderServices({ status: 'loading' });
    expect(screen.getByText('Loading services')).toBeInTheDocument();
    expect(screen.getByTestId('picker-drilldown-discover-metrics')).toBeInTheDocument();
    unmount();

    renderServices({ status: 'error', message: 'prom down' });
    expect(screen.getByText('Could not load the services')).toBeInTheDocument();
    expect(screen.getByText('prom down')).toBeInTheDocument();
    expect(screen.getByTestId('picker-drilldown-discover-metrics')).toBeInTheDocument();
  });
});
