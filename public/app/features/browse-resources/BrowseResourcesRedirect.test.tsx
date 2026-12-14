import { Link, Route, Routes } from 'react-router-dom-v5-compat';
import { render, screen } from 'test/test-utils';

import { locationService, reportInteraction } from '@grafana/runtime';
import { FlagKeys } from '@grafana/runtime/internal';
import { setTestFlags } from '@grafana/test-utils/unstable';

import { BrowseResourcesNotice, BrowseResourcesRedirect } from './BrowseResourcesRedirect';

jest.mock('@grafana/runtime', () => ({
  ...jest.requireActual('@grafana/runtime'),
  get locationService() {
    return jest.requireActual('@grafana/runtime').locationService;
  },
  reportInteraction: jest.fn(),
}));
jest.mock('app/features/notebook/permissions', () => ({ canReadNotebooks: () => true }));

const resources = '/a/grafana-unifiedresourceview-app/resources';

function setup(url: string, { enabled = true, installed = true, notebooks = true } = {}) {
  setTestFlags({
    [FlagKeys.GrafanaBrowseResourcesRedirect]: enabled,
    [FlagKeys.DashboardNotebooks]: notebooks,
  });
  return render(
    <Routes>
      <Route
        path="/dashboards"
        element={<BrowseResourcesRedirect from="dashboards">Original dashboards</BrowseResourcesRedirect>}
      />
      <Route
        path="/notebooks"
        element={<BrowseResourcesRedirect from="notebooks">Original notebooks</BrowseResourcesRedirect>}
      />
      <Route
        path={resources}
        element={
          <>
            <BrowseResourcesNotice />
            Resources list
            <Link to={resources + '?type=dashboard'}>Switch to dashboards</Link>
            <Link to={resources + '?type=notebook&folder=team'}>Open folder</Link>
            <Link to={resources}>All resources</Link>
          </>
        }
      />
    </Routes>,
    {
      historyOptions: { initialEntries: [url] },
      preloadedState: {
        navIndex: installed
          ? { 'plugin-page-grafana-unifiedresourceview-app': { text: 'Resources', url: resources } }
          : {},
      },
    }
  );
}

const originalWidth = window.innerWidth;

afterEach(() => {
  jest.restoreAllMocks();
  jest.clearAllMocks();
  window.innerWidth = originalWidth;
  window.sessionStorage.clear();
  setTestFlags({});
});

describe('Browse resources redirect', () => {
  it.each([
    ['dashboards', 'dashboard'],
    ['notebooks', 'notebook'],
  ])('replaces the %s list with filtered resources and keeps a way back', async (from, type) => {
    const { user } = setup(`/${from}?orgId=7`);

    expect(locationService.getLocation().pathname).toBe(resources);
    expect(locationService.getHistory().action).toBe('REPLACE');
    expect(locationService.getSearchObject()).toEqual({ orgId: '7', type });
    expect(screen.getByRole('link', { name: /Give feedback/ })).toHaveAttribute('target', '_blank');

    expect(reportInteraction).toHaveBeenCalledWith('grafana_resources_redirect_started', { from, surface: 'banner' });
    await user.click(screen.getByRole('link', { name: 'Switch to classic view' }));
    expect(screen.getByText(`Original ${from}`)).toBeInTheDocument();
    expect(locationService.getLocation().search).toBe('?browse=classic&orgId=7');
    expect(reportInteraction).toHaveBeenCalledWith('grafana_resources_redirect_return_clicked', {
      from,
      surface: 'banner',
    });
    expect(reportInteraction).toHaveBeenLastCalledWith('grafana_resources_redirect_feedback_shown', { from });
    expect(screen.getByRole('region', { name: 'Why did you switch back?' })).toBeInTheDocument();
    await user.click(screen.getByRole('button', { name: 'Missing feature' }));
    expect(screen.getByRole('status')).toHaveTextContent('Thanks for helping improve Resources!');
    expect(screen.queryByRole('button', { name: 'Missing feature' })).not.toBeInTheDocument();
    expect(reportInteraction).toHaveBeenCalledWith('grafana_resources_redirect_feedback_submitted', {
      from,
      reason: 'missing_feature',
    });
    expect(screen.queryByText('Why did you switch back?')).not.toBeInTheDocument();
  });

  it.each(['dashboards', 'notebooks'])('keeps %s in classic view until the tab session ends', async (list) => {
    const first = setup('/' + list);
    await first.user.click(screen.getByRole('link', { name: 'Switch to classic view' }));
    first.unmount();

    const next = setup('/' + list);
    expect(screen.getByText('Original ' + list)).toBeInTheDocument();
    next.unmount();

    window.sessionStorage.clear();
    setup('/' + list);
    expect(screen.getByRole('link', { name: 'Switch to classic view' })).toBeInTheDocument();
  });

  it.each(['dashboards', 'notebooks'])('keeps a compact way back after dismissing the %s banner', async (from) => {
    const first = setup('/' + from);
    await first.user.click(screen.getByRole('button', { name: 'Close banner' }));
    expect(reportInteraction).toHaveBeenLastCalledWith('grafana_resources_redirect_banner_dismissed', { from });
    expect(screen.queryByRole('status')).not.toBeInTheDocument();
    expect(screen.queryByRole('link', { name: /Give feedback/ })).not.toBeInTheDocument();
    expect(screen.getByRole('link', { name: 'Switch to classic view' })).toHaveAttribute(
      'href',
      '/' + from + '?browse=classic'
    );
    await first.user.click(screen.getByRole('link', { name: 'All resources' }));
    expect(screen.queryByRole('link', { name: 'Switch to classic view' })).not.toBeInTheDocument();
    first.unmount();

    const next = setup('/' + from + '?orgId=7');
    expect(reportInteraction).toHaveBeenLastCalledWith('grafana_resources_redirect_started', {
      from,
      surface: 'compact',
    });
    expect(locationService.getLocation().pathname).toBe(resources);
    expect(screen.queryByRole('status')).not.toBeInTheDocument();
    await next.user.click(screen.getByRole('link', { name: 'Switch to classic view' }));
    expect(screen.getByText('Original ' + from)).toBeInTheDocument();
    expect(locationService.getLocation().search).toBe('?browse=classic&orgId=7');
    expect(reportInteraction).toHaveBeenCalledWith('grafana_resources_redirect_return_clicked', {
      from,
      surface: 'compact',
    });
    expect(reportInteraction).toHaveBeenLastCalledWith('grafana_resources_redirect_feedback_shown', { from });
    expect(screen.getByRole('region', { name: 'Why did you switch back?' })).toBeInTheDocument();
    next.unmount();

    setup('/' + from);
    expect(screen.getByText('Original ' + from)).toBeInTheDocument();
  });

  it('distinguishes a switch immediately after dismissal from a repeat redirect', async () => {
    const { user } = setup('/notebooks');
    await user.click(screen.getByRole('button', { name: 'Close banner' }));
    await user.click(screen.getByRole('link', { name: 'Switch to classic view' }));
    await user.click(screen.getByRole('button', { name: 'Skip' }));
    expect(jest.mocked(reportInteraction).mock.calls).toEqual([
      ['grafana_resources_redirect_started', { from: 'notebooks', surface: 'banner' }],
      ['grafana_resources_redirect_banner_dismissed', { from: 'notebooks' }],
      ['grafana_resources_redirect_return_clicked', { from: 'notebooks', surface: 'compact' }],
      ['grafana_resources_redirect_feedback_shown', { from: 'notebooks' }],
    ]);
  });

  it('keeps dismissal specific to the list and the redirect entry', async () => {
    const first = setup('/dashboards');
    await first.user.click(screen.getByRole('button', { name: 'Close banner' }));
    await first.user.click(screen.getByRole('link', { name: 'Open folder' }));
    expect(screen.queryByRole('link', { name: 'Switch to classic view' })).not.toBeInTheDocument();
    await first.user.click(screen.getByRole('link', { name: 'Switch to dashboards' }));
    expect(screen.queryByRole('link', { name: 'Switch to classic view' })).not.toBeInTheDocument();
    first.unmount();

    setup('/notebooks');
    expect(screen.getByRole('button', { name: 'Close banner' })).toBeInTheDocument();
  });

  it('asks only once across both lists', async () => {
    const first = setup('/dashboards');
    await first.user.click(screen.getByRole('link', { name: 'Switch to classic view' }));
    await first.user.click(screen.getByRole('button', { name: 'Skip' }));
    expect(reportInteraction).not.toHaveBeenCalledWith(
      'grafana_resources_redirect_feedback_submitted',
      expect.anything()
    );
    expect(screen.queryByRole('status')).not.toBeInTheDocument();
    expect(screen.getByText('Original dashboards')).toBeInTheDocument();
    expect(screen.queryByText('Why did you switch back?')).not.toBeInTheDocument();
    first.unmount();

    const next = setup('/notebooks');
    await next.user.click(screen.getByRole('link', { name: 'Switch to classic view' }));
    expect(screen.getByText('Original notebooks')).toBeInTheDocument();
    expect(screen.queryByText('Why did you switch back?')).not.toBeInTheDocument();
  });

  it.each(['Switch to dashboards', 'Open folder', 'All resources'])(
    'removes the whole banner on plugin navigation: %s',
    async (name) => {
      const { user } = setup('/notebooks');
      expect(screen.getByText('Notebooks now open in Resources.')).toBeInTheDocument();
      await user.click(screen.getByRole('link', { name }));
      expect(screen.queryByRole('status')).not.toBeInTheDocument();
      expect(screen.queryByRole('link', { name: /Give feedback|Switch to classic view/ })).not.toBeInTheDocument();
    }
  );

  it('lets someone try notebooks after choosing classic dashboards', async () => {
    const first = setup('/dashboards');
    await first.user.click(screen.getByRole('link', { name: 'Switch to classic view' }));
    first.unmount();

    setup('/notebooks');
    expect(screen.getByRole('button', { name: 'Close banner' })).toBeInTheDocument();
  });

  it.each(['dashboards', 'notebooks'])('keeps the original %s list on small screens', (list) => {
    window.innerWidth = 390;
    setup('/' + list);
    expect(screen.getByText('Original ' + list)).toBeInTheDocument();
  });

  it('redirects from the medium breakpoint up', () => {
    window.innerWidth = 768;
    const first = setup('/dashboards');
    expect(screen.getByText('Original dashboards')).toBeInTheDocument();
    first.unmount();

    window.innerWidth = 769;
    setup('/dashboards');
    expect(locationService.getLocation().pathname).toBe(resources);
  });

  it('still opens the classic URL when the preference cannot be saved', async () => {
    const { user } = setup('/notebooks');
    jest.spyOn(Storage.prototype, 'setItem').mockImplementation(() => {
      throw new Error('Storage full');
    });
    await user.click(screen.getByRole('link', { name: 'Switch to classic view' }));
    expect(screen.getByText('Original notebooks')).toBeInTheDocument();
    expect(locationService.getLocation().search).toBe('?browse=classic');
  });

  it.each([
    '/dashboards?starred',
    '/dashboards?query=latency',
    '/dashboards?tag=api&tag=db',
    '/dashboards#section',
    '/dashboards?browse=classic',
  ])('keeps the original view at %s', (url) => {
    setup(url);
    expect(reportInteraction).not.toHaveBeenCalled();
    expect(screen.queryByText('Why did you switch back?')).not.toBeInTheDocument();
    expect(screen.getByText('Original dashboards')).toBeInTheDocument();
  });

  it.each(['dashboards', 'notebooks'])('keeps %s available with the flag off or the app missing', (list) => {
    const { unmount } = setup(`/${list}`, { enabled: false });
    expect(screen.getByText(`Original ${list}`)).toBeInTheDocument();
    unmount();
    setup(`/${list}`, { installed: false });
    expect(screen.getByText(`Original ${list}`)).toBeInTheDocument();
  });

  it('leaves the notebooks feature check to the original page when notebooks are disabled', () => {
    setup('/notebooks', { notebooks: false });
    expect(screen.getByText('Original notebooks')).toBeInTheDocument();
  });

  it.each([
    ['?type=dashboard', true],
    ['?type=dashboard&redirectedFrom=dashboards', true],
    ['?redirectedFrom=https://example.org', true],
    ['?redirectedFrom=notebooks', false],
  ] as const)('omits the notice for %s with the flag set to %s', (search, enabled) => {
    setup(resources + search, { enabled });
    expect(reportInteraction).not.toHaveBeenCalled();
    expect(screen.getByText('Resources list')).toBeInTheDocument();
    expect(screen.queryByRole('link', { name: /Give feedback|Switch to classic view/ })).not.toBeInTheDocument();
  });
});
