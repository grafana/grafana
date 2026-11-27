import { http, HttpResponse } from 'msw';

import { dashboardV1APIVersionResolver } from '@grafana/api-clients/rtkq/dashboard/v1beta1';
import { setBackendSrv } from '@grafana/runtime';
import server, { setupMockServer } from '@grafana/test-utils/server';
import { backendSrv } from 'app/core/services/backend_srv';
import { getStatusFromError } from 'app/core/utils/errors';
import { configureStore } from 'app/store/configureStore';

import { fetchTrashPage } from './trashSearchApi';

setBackendSrv(backendSrv);
setupMockServer();

const trashRoute = (version: string) => `/apis/dashboard.grafana.app/${version}/namespaces/:namespace/dashboards/trash`;

function page(name: string) {
  return {
    metadata: { totalHits: 1, totalHitsRelation: 'eq' as const },
    items: [
      {
        resource: { group: 'dashboard.grafana.app', resource: 'dashboards', kind: 'Dashboard', name },
        fields: { title: `Dashboard ${name}` },
      },
    ],
  };
}

describe('fetchTrashPage', () => {
  beforeEach(() => {
    // The fetch dispatches to the app's store rather than owning one.
    configureStore();
  });

  afterEach(() => {
    dashboardV1APIVersionResolver.set('v1beta1');
  });

  it('posts the query with the trash envelope and returns the page', async () => {
    const body = jest.fn();
    server.use(
      http.post(trashRoute('v1beta1'), async ({ request }) => {
        body(await request.json());
        return HttpResponse.json(page('dash-1'));
      })
    );

    const result = await fetchTrashPage({ limit: 10 });

    expect(body).toHaveBeenCalledWith({
      limit: 10,
      apiVersion: 'search.grafana.app/v0alpha1',
      kind: 'TrashQuery',
    });
    expect(result.items?.[0].resource.name).toBe('dash-1');
  });

  it('asks the version the server serves', async () => {
    dashboardV1APIVersionResolver.reset();
    const requested = jest.fn();
    server.use(
      http.get('/apis/dashboard.grafana.app/', () =>
        HttpResponse.json({
          name: 'dashboard.grafana.app',
          versions: [{ groupVersion: 'dashboard.grafana.app/v1', version: 'v1' }],
          preferredVersion: { groupVersion: 'dashboard.grafana.app/v1', version: 'v1' },
        })
      ),
      http.post(trashRoute('v1'), () => {
        requested();
        return HttpResponse.json(page('dash-1'));
      })
    );

    const result = await fetchTrashPage({});

    expect(requested).toHaveBeenCalledTimes(1);
    expect(result.items?.[0].resource.name).toBe('dash-1');
  });

  it('rejects with the server status, so an unbuilt trash index stays distinguishable', async () => {
    server.use(http.post(trashRoute('v1beta1'), () => HttpResponse.json({ message: 'unavailable' }, { status: 503 })));

    const error = await fetchTrashPage({}).catch((reason: unknown) => reason);

    expect(getStatusFromError(error)).toBe(503);
  });
});
