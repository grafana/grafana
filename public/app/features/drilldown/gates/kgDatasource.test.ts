import { type DataSourceInstanceListItem } from '@grafana/data';
import { getDataSourceInstanceList } from '@grafana/runtime';

import { findKnowledgeGraphDatasource, KG_DATASOURCE_TYPE, KG_PROVISIONED_UID } from './kgDatasource';

jest.mock('@grafana/runtime', () => ({
  ...jest.requireActual('@grafana/runtime'),
  getDataSourceInstanceList: jest.fn(),
}));

const listMock = jest.mocked(getDataSourceInstanceList);

function item(uid: string, metaId = KG_DATASOURCE_TYPE): DataSourceInstanceListItem {
  return { uid, name: uid, type: metaId, meta: { id: metaId } } as DataSourceInstanceListItem;
}

describe('findKnowledgeGraphDatasource', () => {
  beforeEach(() => {
    listMock.mockReset();
  });

  it('returns the uid of the only Knowledge Graph datasource', async () => {
    listMock.mockResolvedValue([item('kg-1')]);

    await expect(findKnowledgeGraphDatasource()).resolves.toBe('kg-1');
  });

  it('returns undefined when the stack has no Knowledge Graph datasource', async () => {
    listMock.mockResolvedValue([]);

    await expect(findKnowledgeGraphDatasource()).resolves.toBeUndefined();
  });

  it('prefers the provisioned uid when several instances exist', async () => {
    listMock.mockResolvedValue([item('kg-other'), item(KG_PROVISIONED_UID)]);

    await expect(findKnowledgeGraphDatasource()).resolves.toBe(KG_PROVISIONED_UID);
  });

  it('returns undefined when several instances exist and none is the provisioned one', async () => {
    listMock.mockResolvedValue([item('kg-a'), item('kg-b')]);

    await expect(findKnowledgeGraphDatasource()).resolves.toBeUndefined();
  });

  it('asks for every datasource of the Knowledge Graph type and rejects the built-in Grafana source in its filter', async () => {
    listMock.mockResolvedValue([]);

    await findKnowledgeGraphDatasource();

    expect(listMock).toHaveBeenCalledTimes(1);
    const options = listMock.mock.calls[0][0];
    expect(options?.type).toBe(KG_DATASOURCE_TYPE);
    expect(options?.all).toBe(true);
    expect(options?.filter?.(item('kg-1'))).toBe(true);
    expect(options?.filter?.(item('-- Grafana --', 'grafana'))).toBe(false);
  });
});
