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

afterEach(() => setTestFlags({}));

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

    await user.click(screen.getByRole('link', { name: `Use the original ${label} page` }));
    expect(screen.getByText(`Original ${from}`)).toBeInTheDocument();
    expect(locationService.getLocation().search).toBe('?browse=classic&orgId=7');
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
