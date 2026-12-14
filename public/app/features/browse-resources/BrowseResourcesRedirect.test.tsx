import { Route, Routes } from 'react-router-dom-v5-compat';
import { render, screen } from 'test/test-utils';

import { locationService } from '@grafana/runtime';
import { FlagKeys } from '@grafana/runtime/internal';
import { setTestFlags } from '@grafana/test-utils/unstable';

import { BrowseResourcesNotice, BrowseResourcesRedirect } from './BrowseResourcesRedirect';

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
  window.innerWidth = originalWidth;
  window.sessionStorage.clear();
  setTestFlags({});
});

describe('Browse resources redirect', () => {
  it.each([
    ['dashboards', 'dashboard', 'Dashboards'],
    ['notebooks', 'notebook', 'Notebooks'],
  ])('replaces the %s list with filtered resources and keeps a way back', async (from, type, label) => {
    const { user } = setup(`/${from}?orgId=7`);

    expect(locationService.getLocation().pathname).toBe(resources);
    expect(locationService.getHistory().action).toBe('REPLACE');
    expect(locationService.getSearchObject()).toEqual({ orgId: '7', type, redirectedFrom: from });
    expect(screen.getByRole('link', { name: /Give feedback/ })).toHaveAttribute('target', '_blank');

    expect(screen.getByText(`${label} now open in Resources.`)).toBeInTheDocument();
    await user.click(screen.getByRole('link', { name: 'Use classic view' }));
    expect(screen.getByText(`Original ${from}`)).toBeInTheDocument();
    expect(locationService.getLocation().search).toBe('?browse=classic&orgId=7');
  });

  it.each(['dashboards', 'notebooks'])('keeps %s in classic view until the tab session ends', async (list) => {
    const first = setup('/' + list);
    await first.user.click(screen.getByRole('link', { name: 'Use classic view' }));
    first.unmount();

    const next = setup('/' + list);
    expect(screen.getByText('Original ' + list)).toBeInTheDocument();
    next.unmount();

    window.sessionStorage.clear();
    setup('/' + list);
    expect(screen.getByRole('link', { name: 'Use classic view' })).toBeInTheDocument();
  });

  it('remembers dismissal without disabling redirects or hiding the notice for the other list', async () => {
    const first = setup('/dashboards');
    await first.user.click(screen.getByRole('button', { name: 'Close banner' }));
    expect(screen.queryByRole('status')).not.toBeInTheDocument();
    first.unmount();

    const next = setup('/dashboards');
    expect(locationService.getLocation().pathname).toBe(resources);
    expect(screen.queryByRole('status')).not.toBeInTheDocument();
    next.unmount();

    setup('/notebooks');
    expect(screen.getByText('Notebooks now open in Resources.')).toBeInTheDocument();
  });

  it('lets someone try notebooks after choosing classic dashboards', async () => {
    const first = setup('/dashboards');
    await first.user.click(screen.getByRole('link', { name: 'Use classic view' }));
    first.unmount();

    setup('/notebooks');
    expect(screen.getByText('Notebooks now open in Resources.')).toBeInTheDocument();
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
    await user.click(screen.getByRole('link', { name: 'Use classic view' }));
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
    ['?redirectedFrom=https://example.org', true],
    ['?redirectedFrom=notebooks', false],
  ] as const)('omits the notice for %s with the flag set to %s', (search, enabled) => {
    setup(resources + search, { enabled });
    expect(screen.getByText('Resources list')).toBeInTheDocument();
    expect(screen.queryByRole('link')).not.toBeInTheDocument();
  });
});
