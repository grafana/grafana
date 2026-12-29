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

function setup(
  url: string | ReturnType<typeof locationService.getLocation>,
  { enabled = true, installed = true, notebooks = true } = {}
) {
  setTestFlags({
    [FlagKeys.GrafanaBrowseResourcesRedirect]: enabled,
    [FlagKeys.DashboardNotebooks]: notebooks,
  });
  return render(
    <Routes>
      {(['dashboards', 'notebooks'] as const).map((from) => (
        <Route
          key={from}
          path={'/' + from}
          element={<BrowseResourcesRedirect from={from}>Original {from}</BrowseResourcesRedirect>}
        />
      ))}
      <Route
        path={resources}
        element={
          <>
            <BrowseResourcesNotice />
            Resources list
            <Link replace to="?type=notebook&query=latency">
              Search notebooks
            </Link>
            <Link to="?type=notebook&tag=ops">Filter notebooks</Link>
            <Link replace to="?type=notebook">
              Clear filters
            </Link>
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

const classic = () => screen.getByRole('link', { name: 'Switch to classic view' });
const closeBanner = () => screen.getByRole('button', { name: 'Close banner' });

describe('Browse resources redirect', () => {
  it.each([
    ['dashboards', 'dashboard', 'Dashboards'],
    ['notebooks', 'notebook', 'Notebooks'],
  ])('redirects %s on mobile, prefills feedback and preserves the org on return', async (from, type, answer) => {
    window.innerWidth = 390;
    const { user } = setup(`/${from}?orgId=7`);
    expect(locationService.getLocation().pathname).toBe(resources);
    expect(locationService.getHistory().action).toBe('REPLACE');
    expect(locationService.getSearchObject()).toEqual({ orgId: '7', type });
    const feedback = screen.getByRole('link', { name: /Give feedback/ });
    expect(feedback).toHaveAttribute('target', '_blank');
    expect(feedback).toHaveAttribute(
      'href',
      `https://docs.google.com/forms/d/e/1FAIpQLSeZ42oSJf83qIroMDhA0AwMJroKki5UWR115R9_0jaBZQVPog/viewform?usp=pp_url&entry.768516208=${answer}`
    );

    await user.click(classic());
    expect(screen.getByText(`Original ${from}`)).toBeInTheDocument();
    expect(locationService.getLocation().search).toBe('?browse=classic&orgId=7');
    await user.click(screen.getByRole('button', { name: 'Missing feature' }));
    expect(screen.getByRole('status')).toHaveTextContent('Thanks for helping improve Resources!');
    expect(jest.mocked(reportInteraction).mock.calls).toEqual([
      ['grafana_resources_redirect_started', { from, surface: 'banner' }],
      ['grafana_resources_redirect_return_clicked', { from, surface: 'banner' }],
      ['grafana_resources_redirect_feedback_shown', { from }],
      ['grafana_resources_redirect_feedback_submitted', { from, reason: 'missing_feature' }],
    ]);
  });

  it('remembers dismissal per list and only shows the compact link on redirect entries', async () => {
    const first = setup('/dashboards');
    await first.user.click(closeBanner());
    expect(classic()).toHaveAttribute('href', '/dashboards?browse=classic');
    await first.user.click(screen.getByRole('link', { name: 'Open folder' }));
    expect(screen.queryByRole('link', { name: 'Switch to classic view' })).not.toBeInTheDocument();
    first.unmount();

    const other = setup('/notebooks');
    expect(closeBanner()).toBeInTheDocument();
    other.unmount();

    const next = setup('/dashboards');
    expect(screen.queryByRole('button', { name: 'Close banner' })).not.toBeInTheDocument();
    expect(reportInteraction).toHaveBeenLastCalledWith('grafana_resources_redirect_started', {
      from: 'dashboards',
      surface: 'compact',
    });
    await next.user.click(classic());
    expect(screen.getByText('Original dashboards')).toBeInTheDocument();
  });

  it('tracks compact returns and asks once per list per tab, even after Skip', async () => {
    const first = setup('/notebooks');
    await first.user.click(closeBanner());
    await first.user.click(classic());
    await first.user.click(screen.getByRole('button', { name: 'Skip' }));
    expect(screen.queryByText('Why did you switch back?')).not.toBeInTheDocument();
    expect(jest.mocked(reportInteraction).mock.calls).toEqual([
      ['grafana_resources_redirect_started', { from: 'notebooks', surface: 'banner' }],
      ['grafana_resources_redirect_banner_dismissed', { from: 'notebooks' }],
      ['grafana_resources_redirect_return_clicked', { from: 'notebooks', surface: 'compact' }],
      ['grafana_resources_redirect_feedback_shown', { from: 'notebooks' }],
    ]);
    const returnEntry = locationService.getLocation();
    first.unmount();

    const reload = setup(returnEntry);
    expect(screen.getByText('Original notebooks')).toBeInTheDocument();
    expect(screen.queryByText('Why did you switch back?')).not.toBeInTheDocument();
    reload.unmount();

    const other = setup('/dashboards');
    await other.user.click(classic());
    expect(screen.getByRole('region', { name: 'Why did you switch back?' })).toBeInTheDocument();
    expect(reportInteraction).toHaveBeenLastCalledWith('grafana_resources_redirect_feedback_shown', {
      from: 'dashboards',
    });
  });

  it('keeps the selected list in classic view until the tab session ends', async () => {
    const first = setup('/dashboards');
    await first.user.click(classic());
    first.unmount();
    const next = setup('/dashboards');
    expect(screen.getByText('Original dashboards')).toBeInTheDocument();
    next.unmount();
    window.sessionStorage.clear();
    setup('/dashboards');
    expect(closeBanner()).toBeInTheDocument();
  });

  it('keeps feedback and the classic link while searching and filtering the redirected list', async () => {
    const { user } = setup('/notebooks');
    await user.click(screen.getByRole('link', { name: 'Search notebooks' }));
    expect(screen.getByRole('link', { name: /Give feedback/ })).toHaveAttribute(
      'href',
      expect.stringContaining('=Notebooks')
    );
    await user.click(closeBanner());
    await user.click(screen.getByRole('link', { name: 'Filter notebooks' }));
    expect(classic()).toHaveAttribute('href', '/notebooks?browse=classic');
    await user.click(screen.getByRole('link', { name: 'Clear filters' }));
    expect(screen.queryByRole('link', { name: /Give feedback/ })).not.toBeInTheDocument();
    await user.click(classic());
    expect(screen.getByText('Original notebooks')).toBeInTheDocument();
  });

  it.each(['Switch to dashboards', 'Open folder', 'All resources'])('removes the notice on %s', async (name) => {
    const { user } = setup('/notebooks');
    expect(closeBanner()).toBeInTheDocument();
    await user.click(screen.getByRole('link', { name }));
    expect(screen.queryByRole('link', { name: /Give feedback|Switch to classic view/ })).not.toBeInTheDocument();
    await user.click(screen.getByRole('link', { name: 'Search notebooks' }));
    expect(screen.queryByRole('link', { name: /Give feedback|Switch to classic view/ })).not.toBeInTheDocument();
  });

  it('keeps the return link working when storage is unavailable', async () => {
    jest.spyOn(Storage.prototype, 'setItem').mockImplementation(() => {
      throw new Error('Storage full');
    });
    const { user } = setup('/notebooks');
    await user.click(classic());
    expect(screen.getByText('Original notebooks')).toBeInTheDocument();
  });

  it.each([
    ['/dashboards', { enabled: false }],
    ['/notebooks', { installed: false }],
    ['/notebooks', { notebooks: false }],
    ['/dashboards?starred', {}],
    ['/dashboards?query=latency', {}],
    ['/dashboards#section', {}],
    ['/notebooks?browse=classic', {}],
  ] as const)('bypasses the pilot for %s with %j', (url, options) => {
    setup(url, options);
    expect(screen.getByText(/^Original /)).toBeInTheDocument();
    expect(reportInteraction).not.toHaveBeenCalled();
  });

  it('does not add a notice to a shared Resources URL', () => {
    setup(resources + '?type=dashboard');
    expect(screen.getByText('Resources list')).toBeInTheDocument();
    expect(screen.queryByRole('link', { name: 'Switch to classic view' })).not.toBeInTheDocument();
    expect(reportInteraction).not.toHaveBeenCalled();
  });
});
