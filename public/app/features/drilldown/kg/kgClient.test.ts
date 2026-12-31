import { getBackendSrv } from '@grafana/runtime';

import { searchServices } from './kgClient';

jest.mock('@grafana/runtime', () => ({
  ...jest.requireActual('@grafana/runtime'),
  getBackendSrv: jest.fn(),
}));

const postMock = jest.fn();
const base = { datasourceUid: 'kg-1', startMs: 1000, endMs: 2000 };

function entity(name: string, severity?: string, insights: string[] = []) {
  return {
    id: name.length,
    type: 'Service',
    name,
    scope: { env: 'prod', site: 'us-east', namespace: 'shop' },
    properties: { service_type: 'backend', replicas: 3, tags: ['a'], nested: { a: 1 }, flag: true },
    assertion: {
      severity,
      assertions: insights.map((assertionName) => ({ assertionName })),
    },
  };
}

describe('searchServices', () => {
  beforeEach(() => {
    postMock.mockReset();
    jest.mocked(getBackendSrv).mockReturnValue({ post: postMock } as unknown as ReturnType<typeof getBackendSrv>);
  });

  it('posts the unnamed search, without uninstrumented or jobless services, to the datasource resource path and maps entity fields', async () => {
    postMock.mockResolvedValue({
      data: { entities: [entity('banking', 'critical', ['ErrorRatioBreach', 'LatencyP99Breach'])], lastPage: true },
    });

    const result = await searchServices(base);

    expect(postMock).toHaveBeenCalledWith(
      '/api/datasources/uid/kg-1/resources/api-server/v1/search',
      {
        filterCriteria: [
          {
            entityType: 'Service',
            propertyMatchers: [
              { id: 0, name: 'name', op: 'IS NOT NULL', type: 'String', value: '' },
              { id: 1, name: 'service_type', op: '<>', type: 'String', value: 'un-instrumented' },
              { id: 2, name: 'job', op: 'IS NOT NULL', type: 'String', value: '' },
            ],
          },
        ],
        timeCriteria: { start: 1000, end: 2000 },
      },
      { showErrorAlert: false, abortSignal: undefined }
    );
    expect(result).toEqual({
      status: 'ok',
      complete: true,
      capped: false,
      entities: [
        {
          id: 7,
          name: 'banking',
          type: 'Service',
          env: 'prod',
          site: 'us-east',
          namespace: 'shop',
          serviceType: 'backend',
          properties: { service_type: 'backend', replicas: 3 },
          severity: 'critical',
          insights: [{ name: 'ErrorRatioBreach' }, { name: 'LatencyP99Breach' }],
        },
      ],
    });
  });

  it('matches one service by exact name, and leaves out uninstrumented and jobless ones, when a name is given', async () => {
    postMock.mockResolvedValue({ data: { entities: [], lastPage: true } });

    await searchServices({ ...base, name: 'banking' });

    expect(postMock.mock.calls[0][1].filterCriteria).toEqual([
      {
        entityType: 'Service',
        propertyMatchers: [
          { id: 0, name: 'name', op: '=', type: 'String', value: 'banking' },
          { id: 1, name: 'service_type', op: '<>', type: 'String', value: 'un-instrumented' },
          { id: 2, name: 'job', op: 'IS NOT NULL', type: 'String', value: '' },
        ],
      },
    ]);
  });

  it('maps the severity and category of each insight and drops an unknown severity', async () => {
    postMock.mockResolvedValue({
      data: {
        entities: [
          {
            ...entity('banking', 'critical'),
            assertion: {
              severity: 'critical',
              assertions: [
                { assertionName: 'ErrorRatioBreach', severity: 'critical', category: 'Error' },
                { assertionName: 'Odd', severity: 'catastrophic' },
                { severity: 'warning', category: 'Latency' },
              ],
            },
          },
        ],
      },
    });

    const result = await searchServices(base);

    expect(result.status === 'ok' && result.entities[0].insights).toEqual([
      { name: 'ErrorRatioBreach', severity: 'critical', category: 'Error' },
      { name: 'Odd', severity: undefined, category: undefined },
    ]);
  });

  it('reports a capped search as incomplete even when the graph says it is the last page', async () => {
    postMock.mockResolvedValue({
      data: { entities: [entity('a')], lastPage: true, searchResultsMaxLimitHit: true },
    });

    await expect(searchServices(base)).resolves.toMatchObject({ status: 'ok', complete: false, capped: true });
  });

  it('orders by severity, then insight count, then name', async () => {
    postMock.mockResolvedValue({
      data: {
        entities: [
          entity('zeta'),
          entity('beta', 'warning', ['A']),
          entity('alpha', 'warning', ['A']),
          entity('gamma', 'warning', ['A', 'B']),
          entity('omega', 'critical', ['A']),
          entity('info-svc', 'info', ['A']),
        ],
      },
    });

    const result = await searchServices(base);

    expect(result.status === 'ok' && result.entities.map((e) => e.name)).toEqual([
      'omega',
      'gamma',
      'alpha',
      'beta',
      'info-svc',
      'zeta',
    ]);
  });

  it('treats an unknown severity string as no severity', async () => {
    postMock.mockResolvedValue({ data: { entities: [entity('svc', 'catastrophic')] } });

    const result = await searchServices(base);

    expect(result.status === 'ok' && result.entities[0].severity).toBeUndefined();
  });

  it('caps the list at the limit and reports it incomplete', async () => {
    postMock.mockResolvedValue({
      data: { entities: [entity('a', 'critical'), entity('b', 'warning'), entity('c')], lastPage: true },
    });

    const result = await searchServices({ ...base, limit: 2 });

    expect(result).toMatchObject({ status: 'ok', complete: false });
    expect(result.status === 'ok' && result.entities.map((e) => e.name)).toEqual(['a', 'b']);
  });

  it('reports incomplete when the graph has more pages than the one returned', async () => {
    postMock.mockResolvedValue({ data: { entities: [entity('a')], lastPage: false } });

    await expect(searchServices(base)).resolves.toMatchObject({ status: 'ok', complete: false });
  });

  it('returns an empty list for an empty response', async () => {
    postMock.mockResolvedValue({});

    await expect(searchServices(base)).resolves.toEqual({ status: 'ok', entities: [], complete: true, capped: false });
  });

  it('returns the server message and HTTP status when the request fails with a FetchError', async () => {
    postMock.mockRejectedValue({ status: 502, statusText: 'Bad Gateway', data: { message: 'graph unavailable' } });

    await expect(searchServices(base)).resolves.toEqual({
      status: 'error',
      httpStatus: 502,
      message: 'graph unavailable',
    });
  });

  it('falls back to the status text when a FetchError carries no message', async () => {
    postMock.mockRejectedValue({ status: 403, statusText: 'Forbidden', data: {} });

    await expect(searchServices(base)).resolves.toEqual({
      status: 'error',
      httpStatus: 403,
      message: 'Forbidden',
    });
  });

  it('returns the message of a thrown Error without an HTTP status', async () => {
    postMock.mockRejectedValue(new Error('network down'));

    await expect(searchServices(base)).resolves.toEqual({ status: 'error', message: 'network down' });
  });

  it('encodes the datasource uid in the request path', async () => {
    postMock.mockResolvedValue({});

    await searchServices({ ...base, datasourceUid: 'kg/1' });

    expect(postMock.mock.calls[0][0]).toBe('/api/datasources/uid/kg%2F1/resources/api-server/v1/search');
  });

  it.each([
    { desc: 'empty', name: '' },
    { desc: 'whitespace only', name: '   ' },
  ])('throws without calling the server when the name is $desc', async ({ name }) => {
    await expect(searchServices({ ...base, name })).rejects.toThrow(
      'searchServices needs a non-blank name, or no name to match every service'
    );
    expect(postMock).not.toHaveBeenCalled();
  });

  it('forwards the abort signal and rethrows when the request was aborted', async () => {
    const controller = new AbortController();
    controller.abort();
    postMock.mockRejectedValue(new Error('aborted'));

    await expect(searchServices({ ...base, signal: controller.signal })).rejects.toThrow('aborted');
    expect(postMock.mock.calls[0][2]).toEqual({ showErrorAlert: false, abortSignal: controller.signal });
  });
});
