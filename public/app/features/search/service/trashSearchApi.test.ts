import { HttpResponse, http } from 'msw';

import { setBackendSrv } from '@grafana/runtime';
import { setupMockServer } from '@grafana/test-utils/server';
import { backendSrv } from 'app/core/services/backend_srv';
import { configureStore } from 'app/store/configureStore';

import { fetchTrashPage } from './trashSearchApi';

setBackendSrv(backendSrv);
const server = setupMockServer();
const trashRoute = '/apis/dashboard.grafana.app/v2/namespaces/:namespace/dashboards/trash';

const dash1 = {
  resource: { group: 'dashboard.grafana.app', resource: 'dashboards', kind: 'Dashboard', name: 'dash-1' },
  fields: { title: 'Dashboard 1', deletion_time: 1700000000000 },
};

describe('fetchTrashPage', () => {
  beforeEach(() => {
    configureStore();
  });

  it('asks the server again when a query is repeated', async () => {
    let items: unknown[] = [];
    server.use(
      http.post(trashRoute, () =>
        HttpResponse.json({ metadata: { totalHits: items.length, totalHitsRelation: 'eq' }, items })
      )
    );

    expect((await fetchTrashPage({ limit: 500 })).items).toEqual([]);
    // A dashboard deleted between two identical queries has to show up in the second one.
    items = [dash1];
    expect((await fetchTrashPage({ limit: 500 })).items).toEqual([dash1]);
  });
});
