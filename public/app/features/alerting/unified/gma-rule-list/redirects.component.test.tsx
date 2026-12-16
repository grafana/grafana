import { StrictMode } from 'react';
import { Route, Routes, useLocation } from 'react-router-dom-v5-compat';
import { render, screen, waitFor } from 'test/test-utils';

import { AppEvents, type DataSourceInstanceListItem } from '@grafana/data';
import { appEvents } from 'app/core/app_events';

import { RedirectOldListPage } from './redirects';

// Module bindings are read-only, so spyOn can't replace it.
let dsListPromise: Promise<DataSourceInstanceListItem[]>;
const getDsListMock = jest.fn((_filters?: unknown) => dsListPromise);

jest.mock('@grafana/runtime', () => ({
  ...jest.requireActual('@grafana/runtime'),
  getDataSourceInstanceList: (filters?: unknown) => getDsListMock(filters),
}));

function LocationProbe() {
  const location = useLocation();
  return <div data-testid="location-probe">{`${location.pathname}${location.search}${location.hash}`}</div>;
}

function renderAt(initialPath: string) {
  return render(
    <>
      <Routes>
        <Route path="/alerting/list" element={<RedirectOldListPage />} />
        <Route path="*" element={null} />
      </Routes>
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
    getDsListMock.mockClear();
    dsListPromise = Promise.resolve([
      { uid: 'prom-uid', type: 'prometheus', name: 'Prometheus', meta: {} as DataSourceInstanceListItem['meta'] },
    ]);
  });

  it('asks for the full instance list ({ all: true }) so uncommon datasource types still resolve', async () => {
    renderAt('/alerting/list');
    await waitForNavigation();
    expect(getDsListMock).toHaveBeenCalledWith({ all: true });
  });

  it('preserves the URL hash on the destination', async () => {
    renderAt('/alerting/list?alertState=firing#folder-abc');

    await waitForNavigation();
    expect(currentLocation()).toBe('/alerting/rules/alert?search=state%3Afiring#folder-abc');
  });

  it('shows the Redirecting… placeholder while the data source list is resolving', async () => {
    let releaseDsList = () => {};
    dsListPromise = new Promise((resolve) => {
      releaseDsList = () => resolve([]);
    });

    renderAt('/alerting/list');

    expect(await screen.findByText(/Redirecting/i)).toBeInTheDocument();
    expect(currentLocation()).toBe('/alerting/list');

    releaseDsList();
    await waitForNavigation();
    expect(currentLocation()).toBe('/alerting/rules/alert');
  });

  it.each([
    ['a name', '?dataSource=Prometheus', 'datasource%3Aprom-uid'],
    ['a UID', '?dataSource=loki-uid', 'datasource%3Aloki-uid'],
    ['a name that is also another UID', '?dataSource=prom-uid', 'datasource%3Aloki-uid'],
  ])('resolves %s to its data source UID', async (_, search, expected) => {
    dsListPromise = Promise.resolve([
      { uid: 'prom-uid', type: 'prometheus', name: 'Prometheus', meta: {} as DataSourceInstanceListItem['meta'] },
      { uid: 'loki-uid', type: 'loki', name: 'prom-uid', meta: {} as DataSourceInstanceListItem['meta'] },
    ]);
    renderAt(`/alerting/list${search}`);
    await waitForNavigation();
    expect(currentLocation()).toBe(`/alerting/rules/alert?search=${expected}`);
  });

  it('still redirects when the data source list fails to load, preserving the user data source value', async () => {
    dsListPromise = Promise.reject(new Error('backend down'));
    // Rejected before the component attaches its handler.
    dsListPromise.catch(() => {});

    renderAt('/alerting/list?dataSource=prometheus');

    await waitForNavigation();
    expect(currentLocation()).toBe('/alerting/rules/alert?search=datasource%3Aprometheus');
  });

  it('shows one warning that names the dropped filters', async () => {
    const publish = jest.spyOn(appEvents, 'publish').mockImplementation(() => {});
    try {
      renderAt('/alerting/list?search=group%3Amy-group%20source%3Adatasource');
      await waitForNavigation();

      const warnings = publish.mock.calls.filter(
        ([event]) => (event as { type: string }).type === AppEvents.alertWarning.name
      );
      expect(warnings).toHaveLength(1);
      expect(warnings[0][0].payload).toEqual([
        'The following filters are no longer supported and were removed: group, source',
      ]);
    } finally {
      publish.mockRestore();
    }
  });

  it('fires the dropped-filters toast only once under StrictMode (dev double-mount)', async () => {
    const publish = jest.spyOn(appEvents, 'publish').mockImplementation(() => {});
    try {
      render(
        <StrictMode>
          <RedirectOldListPage />
          <LocationProbe />
        </StrictMode>,
        { historyOptions: { initialEntries: ['/alerting/list?search=group%3Amy-group'] } }
      );
      await waitForNavigation();

      const warnings = publish.mock.calls.filter(
        ([event]) => (event as { type: string }).type === AppEvents.alertWarning.name
      );
      expect(warnings).toHaveLength(1);
    } finally {
      publish.mockRestore();
    }
  });
});
