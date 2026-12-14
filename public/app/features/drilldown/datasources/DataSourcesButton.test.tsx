import { render, screen } from 'test/test-utils';

import { type DataSourceInstanceSettings } from '@grafana/data';
import { DataSourcePicker, locationService } from '@grafana/runtime';

import { DataSourcesButton } from './DataSourcesButton';

jest.mock('@grafana/runtime', () => ({
  ...jest.requireActual('@grafana/runtime'),
  // The picker lists data sources through the data source service. A test double shows what it was given and lets
  // a test choose or clear a value.
  DataSourcePicker: jest.fn(),
}));

const pickerMock = jest.mocked(DataSourcePicker);
const partial = jest.spyOn(locationService, 'partial').mockImplementation(() => {});

function renderButton(search = '', knowledgeGraph = true) {
  return render(<DataSourcesButton knowledgeGraph={knowledgeGraph} />, {
    historyOptions: { initialEntries: [`/drilldown${search}`] },
  });
}

beforeEach(() => {
  partial.mockClear();
  pickerMock.mockReset();
  pickerMock.mockImplementation(({ inputId, type, current, noDefault, placeholder, onChange, onClear }) => (
    <div
      data-testid={`picker-${inputId}`}
      data-type={JSON.stringify(type)}
      data-current={typeof current === 'string' ? current : JSON.stringify(current)}
      data-no-default={String(noDefault)}
      title={placeholder}
    >
      <button onClick={() => onChange({ uid: `${inputId}-chosen` } as DataSourceInstanceSettings)}>
        choose {inputId}
      </button>
      <button onClick={() => onClear?.()}>clear {inputId}</button>
    </div>
  ));
});

describe('DataSourcesButton', () => {
  it('opens a picker for metrics, logs, traces and profiles, each for the data source types of its signal', async () => {
    const { user } = renderButton();

    expect(screen.queryByRole('dialog')).not.toBeInTheDocument();
    await user.click(screen.getByRole('button', { name: 'Data sources' }));

    expect(screen.getByRole('dialog', { name: 'Data sources' })).toBeInTheDocument();
    const types = ['metrics', 'logs', 'traces', 'profiles'].map(
      (signal) => screen.getByTestId(`picker-drilldown-data-source-${signal}`).dataset.type
    );
    expect(types).toEqual(['["prometheus"]', '["loki"]', '["tempo"]', '["grafana-pyroscope-datasource"]']);
    for (const label of ['Metrics', 'Logs', 'Traces', 'Profiles']) {
      expect(screen.getByText(label)).toBeInTheDocument();
    }
  });

  it('says in each picker that the Knowledge Graph chooses until a data source is picked', async () => {
    const { user } = renderButton();
    await user.click(screen.getByRole('button', { name: 'Data sources' }));

    expect(screen.getByTestId('picker-drilldown-data-source-logs')).toHaveAttribute(
      'title',
      'Set by the Knowledge Graph for each service'
    );
  });

  it('starts each picker empty when a Knowledge Graph chooses', async () => {
    const { user } = renderButton('', true);
    await user.click(screen.getByRole('button', { name: 'Data sources' }));

    for (const signal of ['metrics', 'logs', 'traces', 'profiles']) {
      const picker = screen.getByTestId(`picker-drilldown-data-source-${signal}`);
      expect(picker.dataset.current).toBe('null');
      expect(picker.dataset.noDefault).toBe('true');
    }
  });

  it('starts each picker on the default data source of its type when there is no Knowledge Graph', async () => {
    const { user } = renderButton('?var-ds-logs=loki-9', false);
    await user.click(screen.getByRole('button', { name: 'Data sources' }));

    const current = ['metrics', 'logs', 'traces', 'profiles'].map(
      (signal) => screen.getByTestId(`picker-drilldown-data-source-${signal}`).dataset.current
    );
    expect(current).toEqual([
      '{"type":"prometheus"}',
      'loki-9',
      '{"type":"tempo"}',
      '{"type":"grafana-pyroscope-datasource"}',
    ]);
    expect(screen.getByTestId('picker-drilldown-data-source-metrics').dataset.noDefault).toBe('false');
  });

  it('writes nothing for a default it only shows, and writes a pick over it', async () => {
    const { user } = renderButton('', false);
    await user.click(screen.getByRole('button', { name: 'Data sources' }));
    expect(screen.getByRole('button', { name: 'Apply' })).toBeDisabled();

    await user.click(screen.getByRole('button', { name: 'choose drilldown-data-source-logs' }));
    await user.click(screen.getByRole('button', { name: 'Apply' }));

    expect(partial).toHaveBeenCalledWith({ 'var-ds-logs': 'drilldown-data-source-logs-chosen' }, undefined);
  });

  it('shows the data source the URL names for a signal', async () => {
    const { user } = renderButton('?var-ds-logs=loki-9');
    await user.click(screen.getByRole('button', { name: 'Data sources' }));

    expect(screen.getByTestId('picker-drilldown-data-source-logs').dataset.current).toBe('loki-9');
    expect(screen.getByTestId('picker-drilldown-data-source-traces').dataset.current).toBe('null');
  });

  it('keeps Apply off until a choice differs from the URL, and writes only what changed', async () => {
    const { user } = renderButton('?var-ds-metrics=prom-1');
    await user.click(screen.getByRole('button', { name: 'Data sources' }));
    expect(screen.getByRole('button', { name: 'Apply' })).toBeDisabled();

    await user.click(screen.getByRole('button', { name: 'choose drilldown-data-source-logs' }));
    expect(screen.getByRole('button', { name: 'Apply' })).toBeEnabled();
    await user.click(screen.getByRole('button', { name: 'Apply' }));

    expect(partial).toHaveBeenCalledTimes(1);
    expect(partial).toHaveBeenCalledWith({ 'var-ds-logs': 'drilldown-data-source-logs-chosen' }, undefined);
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument();
  });

  it('writes every changed signal in one update', async () => {
    const { user } = renderButton();
    await user.click(screen.getByRole('button', { name: 'Data sources' }));

    await user.click(screen.getByRole('button', { name: 'choose drilldown-data-source-logs' }));
    await user.click(screen.getByRole('button', { name: 'choose drilldown-data-source-traces' }));
    await user.click(screen.getByRole('button', { name: 'Apply' }));

    expect(partial).toHaveBeenCalledTimes(1);
    expect(partial).toHaveBeenCalledWith(
      {
        'var-ds-logs': 'drilldown-data-source-logs-chosen',
        'var-ds-traces': 'drilldown-data-source-traces-chosen',
      },
      undefined
    );
  });

  it('clears a signal that the URL names, so it goes back to the Knowledge Graph data source', async () => {
    const { user } = renderButton('?var-ds-logs=loki-9');
    await user.click(screen.getByRole('button', { name: 'Data sources' }));

    await user.click(screen.getByRole('button', { name: 'clear drilldown-data-source-logs' }));
    await user.click(screen.getByRole('button', { name: 'Apply' }));

    expect(partial).toHaveBeenCalledWith({ 'var-ds-logs': null }, undefined);
  });

  it('does not write when a signal that was never chosen is cleared', async () => {
    const { user } = renderButton();
    await user.click(screen.getByRole('button', { name: 'Data sources' }));

    await user.click(screen.getByRole('button', { name: 'clear drilldown-data-source-logs' }));

    expect(screen.getByRole('button', { name: 'Apply' })).toBeDisabled();
  });

  it('closes without writing on Cancel', async () => {
    const { user } = renderButton();
    await user.click(screen.getByRole('button', { name: 'Data sources' }));
    await user.click(screen.getByRole('button', { name: 'choose drilldown-data-source-logs' }));

    await user.click(screen.getByRole('button', { name: 'Cancel' }));

    expect(partial).not.toHaveBeenCalled();
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument();
  });
});
