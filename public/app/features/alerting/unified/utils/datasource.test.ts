import { setupDataSources } from '../testSetup/datasources';
import { mockDataSource } from '../testSetup/mockDataSource';

import { getDatasourceAPIUidAsync } from './datasource';

it('resolves an Alertmanager without query capabilities by name', async () => {
  setupDataSources(
    mockDataSource({ name: 'Prometheus', uid: 'prometheus-uid' }, { id: 'prometheus', metrics: true }),
    mockDataSource(
      { name: 'External Alertmanager', uid: 'alertmanager-uid', type: 'alertmanager' },
      { id: 'alertmanager', metrics: false }
    )
  );

  await expect(getDatasourceAPIUidAsync('External Alertmanager')).resolves.toBe('alertmanager-uid');
});
