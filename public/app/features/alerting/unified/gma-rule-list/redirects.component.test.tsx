import { useLocation } from 'react-router-dom-v5-compat';
import { act, render, screen, waitFor } from 'test/test-utils';

import { type DataSourceInstanceListItem } from '@grafana/data';

import { RedirectOldListPage, __resetDataSourceResolutionCacheForTests } from './redirects';

// Control the promise `getDataSourceInstanceList` returns per-test without touching the real cache.
// Module-exported bindings are read-only, so jest.mock with a factory is required (spyOn fails).
let dsListPromise: Promise<DataSourceInstanceListItem[]>;

jest.mock('@grafana/runtime', () => ({
  ...jest.requireActual('@grafana/runtime'),
  getDataSourceInstanceList: () => dsListPromise,
}));

// Reads the live router location rather than the global locationService — jest.mock's module
// substitution makes the global tricky to track across the test boundary.
function LocationProbe() {
  const location = useLocation();
  return <div data-testid="location-probe">{`${location.pathname}${location.search}${location.hash}`}</div>;
}

function renderAt(initialPath: string) {
  return render(
    <>
      <RedirectOldListPage />
      <LocationProbe />
    </>,
    { historyOptions: { initialEntries: [initialPath] } }
  );
}

function currentLocation(): string {
  return screen.getByTestId('location-probe').textContent ?? '';
}

async function waitForNavigation(): Promise<void> {
  await waitFor(() => expect(currentLocation()).not.toBe('/alerting/list'));
}

describe('RedirectOldListPage', () => {
  beforeEach(() => {
    __resetDataSourceResolutionCacheForTests();
    dsListPromise = Promise.resolve([
      { uid: 'prom-uid', type: 'prometheus', name: 'Prometheus', meta: {} as DataSourceInstanceListItem['meta'] },
    ]);
  });

  it('preserves the URL hash on the destination', async () => {
    // React 19 complains when a use() suspension inside render's internal act isn't awaited.
    // Wrapping render in act and awaiting it covers both the mount and the Suspense retry.
    // eslint-disable-next-line testing-library/no-unnecessary-act
    await act(async () => {
      renderAt('/alerting/list?alertState=firing#folder-abc');
    });

    await waitForNavigation();
    expect(currentLocation()).toBe('/alerting/rules/alert?search=state%3Afiring#folder-abc');
  });

  it('shows the Redirecting… placeholder while the data source list is resolving', async () => {
    let releaseDsList = () => {};
    dsListPromise = new Promise((resolve) => {
      releaseDsList = () => resolve([]);
    });

    // eslint-disable-next-line testing-library/no-unnecessary-act
    await act(async () => {
      renderAt('/alerting/list');
    });

    expect(await screen.findByText(/Redirecting/i)).toBeInTheDocument();
    expect(currentLocation()).toBe('/alerting/list');

    // eslint-disable-next-line testing-library/no-unnecessary-act
    await act(async () => {
      releaseDsList();
    });
    await waitForNavigation();
    expect(currentLocation()).toBe('/alerting/rules/alert');
  });

  it('still redirects when the data source list fails to load, preserving the user data source value', async () => {
    // The rejection itself needs to be awaited inside act so it doesn't surface as an unhandled
    // rejection in the test's console-error log.
    dsListPromise = Promise.reject(new Error('backend down'));
    // Swallow the unhandled-rejection microtask queued by Promise.reject before the catch wires up.
    dsListPromise.catch(() => {});

    // eslint-disable-next-line testing-library/no-unnecessary-act
    await act(async () => {
      renderAt('/alerting/list?dataSource=prometheus');
    });

    await waitForNavigation();
    // preserveUnknownDatasources keeps the user's value rather than dropping the filter with a warning.
    expect(currentLocation()).toBe('/alerting/rules/alert?search=datasource%3Aprometheus');
  });
});
