import { render, screen } from '@testing-library/react';
import { TestProvider } from 'test/helpers/TestProvider';

import { config, setPluginComponentHook, setPluginComponentsHook, setPluginLinksHook } from '@grafana/runtime';

import { DRILLDOWN_HOMEPAGE_COMPONENT_ID, DrilldownLandingPage } from './DrilldownLandingPage';

describe('DrilldownLandingPage', () => {
  beforeEach(() => {
    config.bootData.navTree = [
      {
        text: 'Drilldown',
        id: 'drilldown',
        url: '/drilldown',
        children: [{ text: 'Logs', id: 'logs', url: '/a/logs', subTitle: 'Explore logs' }],
      },
    ];
    setPluginComponentsHook(() => ({ components: [], isLoading: false }));
    setPluginLinksHook(() => ({ links: [], isLoading: false }));
  });

  const setup = () =>
    render(
      <TestProvider>
        <DrilldownLandingPage />
      </TestProvider>
    );

  it('renders the exposed homepage when the Drilldown app provides it', () => {
    const requestedIds: string[] = [];
    setPluginComponentHook((id) => {
      requestedIds.push(id);
      return { component: () => <div>Exposed homepage</div>, isLoading: false };
    });

    setup();

    expect(requestedIds).toContain(DRILLDOWN_HOMEPAGE_COMPONENT_ID);
    expect(screen.getByText('Exposed homepage')).toBeInTheDocument();
    expect(screen.queryByRole('link', { name: 'Logs' })).not.toBeInTheDocument();
  });

  it('renders the nav landing page when the component does not exist', () => {
    setPluginComponentHook(() => ({ component: null, isLoading: false }));

    setup();

    expect(screen.getByRole('link', { name: 'Logs' })).toBeInTheDocument();
  });

  it('renders nothing while the component is loading', () => {
    setPluginComponentHook(() => ({ component: null, isLoading: true }));

    setup();

    expect(screen.queryByRole('link', { name: 'Logs' })).not.toBeInTheDocument();
    expect(screen.queryByText('Exposed homepage')).not.toBeInTheDocument();
  });
});
