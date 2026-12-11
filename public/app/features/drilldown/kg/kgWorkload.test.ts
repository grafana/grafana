import { getBackendSrv } from '@grafana/runtime';

import { fetchRunsOnWorkload } from './kgWorkload';

jest.mock('@grafana/runtime', () => ({
  ...jest.requireActual('@grafana/runtime'),
  getBackendSrv: jest.fn(),
}));

const postMock = jest.fn();
const base = { datasourceUid: 'kg-1', entity: { id: 10, env: 'ops-eu-south-0' }, startMs: 1000, endMs: 2000 };

// The shape of the answer on the stack: the service, the services it calls, and the workload it runs on.
const answer = {
  data: {
    entities: [
      { id: 10, name: 'grafana-router', properties: { job: 'grafana-router' }, scope: { env: 'ops-eu-south-0' } },
      { id: 11, name: 'storage-api', properties: { job: 'storage-api' }, scope: { env: 'ops-eu-south-0' } },
      {
        id: 12,
        name: 'router',
        properties: {
          cluster: 'ops-eu-south-0',
          container: 'router',
          job: 'grafana-router/router',
          workload: 'router',
        },
        scope: { env: 'ops-eu-south-0', namespace: 'grafana-router' },
      },
    ],
    edges: [
      { type: 'CALLS', source: 10, destination: 11 },
      { type: 'RUNS_ON', source: 10, destination: 12 },
    ],
  },
};

describe('fetchRunsOnWorkload', () => {
  beforeEach(() => {
    postMock.mockReset();
    jest.mocked(getBackendSrv).mockReturnValue({ post: postMock } as unknown as ReturnType<typeof getBackendSrv>);
  });

  it('asks for the entities connected to the service, in the scope it was found in', async () => {
    postMock.mockResolvedValue(answer);

    await fetchRunsOnWorkload(base);

    expect(postMock).toHaveBeenCalledWith(
      '/api/datasources/uid/kg-1/resources/api-server/v1/search',
      {
        definitionId: 4,
        bindings: { id: 10, entityType: 'Service' },
        timeCriteria: { start: 1000, end: 2000 },
        scopeCriteria: { nameAndValues: { env: ['ops-eu-south-0'] } },
      },
      { showErrorAlert: false, abortSignal: undefined }
    );
  });

  it('leaves the scope out for a service with no env', async () => {
    postMock.mockResolvedValue(answer);

    await fetchRunsOnWorkload({ ...base, entity: { id: 10, env: undefined } });

    expect(postMock.mock.calls[0][1]).not.toHaveProperty('scopeCriteria');
  });

  it('returns the workload at the end of the RUNS_ON edge, with its namespace, cluster and container', async () => {
    postMock.mockResolvedValue(answer);

    await expect(fetchRunsOnWorkload(base)).resolves.toEqual({
      name: 'router',
      namespace: 'grafana-router',
      cluster: 'ops-eu-south-0',
      container: 'router',
    });
  });

  it('ignores an edge of another type, and a RUNS_ON edge that starts at another entity', async () => {
    postMock.mockResolvedValue({
      data: {
        ...answer.data,
        edges: [
          { type: 'CALLS', source: 10, destination: 12 },
          { type: 'RUNS_ON', source: 11, destination: 12 },
        ],
      },
    });

    await expect(fetchRunsOnWorkload(base)).resolves.toBeUndefined();
  });

  it('has no workload when the edge points at an entity the answer does not hold', async () => {
    postMock.mockResolvedValue({
      data: { entities: answer.data.entities, edges: [{ type: 'RUNS_ON', source: 10, destination: 99 }] },
    });

    await expect(fetchRunsOnWorkload(base)).resolves.toBeUndefined();
  });

  it('has no workload when the service has no edges, as ad has none', async () => {
    postMock.mockResolvedValue({ data: { entities: [answer.data.entities[0]], edges: [] } });

    await expect(fetchRunsOnWorkload(base)).resolves.toBeUndefined();
    postMock.mockResolvedValue({});
    await expect(fetchRunsOnWorkload(base)).resolves.toBeUndefined();
  });

  it('keeps only the labels the workload has, trimmed', async () => {
    postMock.mockResolvedValue({
      data: {
        entities: [{ id: 12, name: ' router ', properties: { cluster: ' c ', container: '' }, scope: {} }],
        edges: [{ type: 'RUNS_ON', source: 10, destination: 12 }],
      },
    });

    await expect(fetchRunsOnWorkload(base)).resolves.toEqual({
      name: 'router',
      namespace: undefined,
      cluster: 'c',
      container: undefined,
    });
  });

  it('has no workload when the request fails, because the workload only adds to what the service shows', async () => {
    postMock.mockRejectedValue(new Error('500'));

    await expect(fetchRunsOnWorkload(base)).resolves.toBeUndefined();
  });

  it('forwards the abort signal and rethrows when the request was aborted', async () => {
    const controller = new AbortController();
    postMock.mockImplementation(async () => {
      controller.abort();
      throw new Error('aborted');
    });

    await expect(fetchRunsOnWorkload({ ...base, signal: controller.signal })).rejects.toThrow('aborted');
    expect(postMock.mock.calls[0][2]).toEqual({ showErrorAlert: false, abortSignal: controller.signal });
  });
});
