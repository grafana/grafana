import { act, render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { type ReactElement } from 'react';

import { type KgEntity } from '../kg/kgTypes';
import { type PanelStates, usePanelSeries } from '../panels/usePanelSeries';
import { type ServiceTargets } from '../telemetry/useSignalTargets';

import { ServiceCard } from './ServiceCard';

jest.mock('../panels/usePanelSeries', () => ({ usePanelSeries: jest.fn() }));

jest.mock('@grafana/runtime', () => ({
  ...jest.requireActual('@grafana/runtime'),
  PanelRenderer: jest.fn(() => <div data-testid="chart" />),
}));

// The panels read the data source names asynchronously. Rendering inside act lets that state settle first.
async function renderCard(ui: ReactElement) {
  let result: ReturnType<typeof render>;
  await act(async () => {
    result = render(ui);
  });
  return result!;
}

const usePanelSeriesMock = jest.mocked(usePanelSeries);
const range = { startMs: 1_700_000_040_000, endMs: 1_700_003_640_000 };

const entity: KgEntity = {
  id: 1,
  name: 'banking',
  type: 'Service',
  env: 'prod',
  site: 'us-east',
  namespace: 'shop',
  properties: {},
  insights: [],
};

const targets: ServiceTargets = {
  trace: { status: 'not-configured' },
  metric: { status: 'not-configured' },
  log: { status: 'not-configured' },
  profile: { status: 'not-configured' },
};

const states: PanelStates = {
  traces: { status: 'empty' },
  metrics: { status: 'not-configured' },
  logs: { status: 'loading' },
  profiles: { status: 'error', message: 'down' },
};

describe('ServiceCard', () => {
  beforeEach(() => {
    usePanelSeriesMock.mockReset().mockReturnValue(states);
  });

  it('shows the service name with the scope it was found in', async () => {
    await renderCard(<ServiceCard entity={entity} targets={targets} range={range} />);

    expect(screen.getByRole('heading', { name: 'banking' })).toBeInTheDocument();
    expect(screen.getByRole('region', { name: 'banking' })).toBeInTheDocument();
    expect(screen.getByText('prod · us-east · shop')).toBeInTheDocument();
  });

  it('leaves out the parts of the scope the service does not have, and the scope line when it has none', async () => {
    const { rerender } = await renderCard(
      <ServiceCard entity={{ ...entity, site: undefined }} targets={targets} range={range} />
    );
    expect(screen.getByText('prod · shop')).toBeInTheDocument();

    rerender(
      <ServiceCard
        entity={{ ...entity, env: undefined, site: undefined, namespace: undefined }}
        targets={targets}
        range={range}
      />
    );
    expect(screen.queryByText(/·/)).not.toBeInTheDocument();
  });

  it('loads the panels of this service for the range and shows each with its own state', async () => {
    await renderCard(<ServiceCard entity={entity} targets={targets} range={range} />);

    expect(usePanelSeriesMock).toHaveBeenCalledWith(targets, range);
    expect(screen.getByRole('heading', { name: 'Traces' })).toBeInTheDocument();
    expect(screen.getByRole('heading', { name: 'Metrics' })).toBeInTheDocument();
    expect(screen.getByRole('heading', { name: 'Logs' })).toBeInTheDocument();
    expect(screen.getByRole('heading', { name: 'Profiles' })).toBeInTheDocument();
    expect(screen.getByText('No spans in this time range')).toBeInTheDocument();
    expect(screen.getByText('Not set up yet')).toBeInTheDocument();
    expect(screen.getByText('Not measured')).toBeInTheDocument();
    // Only the logs panel is loading, so there is exactly one loading bar.
    expect(screen.getByLabelText('Panel loading bar')).toBeInTheDocument();
    expect(screen.queryByText('No log lines in this time range')).not.toBeInTheDocument();
  });

  it('marks the service the user searched last, and no other', async () => {
    const { rerender } = await renderCard(<ServiceCard entity={entity} targets={targets} range={range} lastSearched />);
    expect(screen.getByText('Last searched')).toBeInTheDocument();

    rerender(<ServiceCard entity={entity} targets={targets} range={range} />);
    expect(screen.queryByText('Last searched')).not.toBeInTheDocument();
  });
  describe('unpin', () => {
    it('offers to unpin the last searched service and calls the handler', async () => {
      const onUnpin = jest.fn();
      await renderCard(<ServiceCard entity={entity} targets={targets} range={range} lastSearched onUnpin={onUnpin} />);

      await userEvent.click(screen.getByRole('button', { name: 'Unpin banking' }));

      expect(onUnpin).toHaveBeenCalledTimes(1);
    });

    it('has no unpin button on a service that is not the last searched', async () => {
      await renderCard(<ServiceCard entity={entity} targets={targets} range={range} onUnpin={jest.fn()} />);

      expect(screen.queryByRole('button', { name: /Unpin/ })).not.toBeInTheDocument();
    });

    it('has no unpin button without a handler', async () => {
      await renderCard(<ServiceCard entity={entity} targets={targets} range={range} lastSearched />);

      expect(screen.queryByRole('button', { name: /Unpin/ })).not.toBeInTheDocument();
    });
  });
});
