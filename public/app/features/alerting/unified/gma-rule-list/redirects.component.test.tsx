import { StrictMode } from 'react';
import { Route, Routes, useLocation } from 'react-router-dom-v5-compat';
import { render, screen, waitFor } from 'test/test-utils';

import { AppEvents, type DataSourceInstanceListItem } from '@grafana/data';
import { appEvents } from 'app/core/app_events';

import { RedirectOldListPage } from './redirects';

const prometheus = { uid: 'prom-uid', type: 'prometheus', name: 'Prometheus', meta: {} } as DataSourceInstanceListItem;

// Module bindings are read-only, so spyOn can't replace it. Only the full list holds every data source.
let dsListPromise: Promise<DataSourceInstanceListItem[]>;
jest.mock('@grafana/runtime', () => ({
  ...jest.requireActual('@grafana/runtime'),
  getDataSourceInstanceList: (filters?: { all?: boolean }) => (filters?.all ? dsListPromise : Promise.resolve([])),
}));

function LocationProbe() {
  const location = useLocation();
  return <div data-testid="location-probe">{`${location.pathname}${location.search}${location.hash}`}</div>;
}

function renderAt(initialPath: string) {
  return render(
    <StrictMode>
      <Routes>
        <Route path="/alerting/list" element={<RedirectOldListPage />} />
        <Route path="*" element={null} />
      </Routes>
      <LocationProbe />
    </StrictMode>,
    { historyOptions: { initialEntries: [initialPath] } }
  );
}

function currentLocation(): string {
  return screen.getByTestId('location-probe').textContent ?? '';
}

async function waitForNavigation(): Promise<void> {
  await waitFor(() => expect(currentLocation()).not.toMatch(/^\/alerting\/list\b/));
}

describe('RedirectOldListPage', () => {
  beforeEach(() => {
    dsListPromise = Promise.resolve([prometheus]);
  });

  it('resolves data source names against every data source and keeps the hash', async () => {
    renderAt('/alerting/list?dataSource=Prometheus#folder-abc');

    await waitForNavigation();
    expect(currentLocation()).toBe('/alerting/rules/alert?search=datasource%3Aprom-uid#folder-abc');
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

  it('drops and reports the data source filter when the data source list fails to load', async () => {
    dsListPromise = Promise.reject(new Error('backend down'));
    // Rejected before the component attaches its handler.
    dsListPromise.catch(() => {});
    const publish = jest.spyOn(appEvents, 'publish').mockImplementation(() => {});
    try {
      renderAt('/alerting/list?dataSource=Prometheus&search=cpu');

      await waitForNavigation();
      expect(currentLocation()).toBe('/alerting/rules/alert?search=cpu');
      expect(publish).toHaveBeenCalledWith(
        expect.objectContaining({
          payload: ['The following filters are no longer supported and were removed: datasource'],
        })
      );
    } finally {
      publish.mockRestore();
    }
  });

  it('shows one warning that names the dropped filters, also under StrictMode', async () => {
    const publish = jest.spyOn(appEvents, 'publish').mockImplementation(() => {});
    try {
      renderAt('/alerting/list?search=group%3Amy-group%20source%3Adatasource');
      await waitForNavigation();

      const warnings = publish.mock.calls.filter(
        ([event]) => (event as { type: string }).type === AppEvents.alertWarning.name
      );
      expect(warnings.map(([event]) => event.payload)).toEqual([
        ['The following filters are no longer supported and were removed: group, source'],
      ]);
    } finally {
      publish.mockRestore();
    }
  });
});
