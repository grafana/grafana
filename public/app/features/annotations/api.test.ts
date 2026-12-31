import { type BackendSrv, config, setBackendSrv } from '@grafana/runtime';
import { FlagKeys, getFeatureFlagClient } from '@grafana/runtime/internal';

import { annotationServer } from './api';
import { isAnnotationApiAvailable } from './isAnnotationApiAvailable';

jest.mock('./isAnnotationApiAvailable');
jest.mock('@grafana/runtime/internal', () => ({
  ...jest.requireActual('@grafana/runtime/internal'),
  getFeatureFlagClient: jest.fn(),
}));

const mockIsAnnotationApiAvailable = jest.mocked(isAnnotationApiAvailable);
const mockGetFeatureFlagClient = jest.mocked(getFeatureFlagClient);
const getBooleanValueFn = jest.fn();

// stubFFEnabled toggles only the KubernetesAnnotationsClient flag; any other
// flag key falls through to the default the caller supplied.
function stubFFEnabled(enabled: boolean) {
  getBooleanValueFn.mockImplementation((key: string, defaultValue: boolean) =>
    key === FlagKeys.GrafanaKubernetesAnnotationsClient ? enabled : defaultValue
  );
}

const postFn = jest.fn();
const putFn = jest.fn();
const patchFn = jest.fn();
const deleteFn = jest.fn();
const getFn = jest.fn();

beforeAll(() => {
  setBackendSrv({
    post: postFn,
    put: putFn,
    patch: patchFn,
    delete: deleteFn,
    get: getFn,
  } as unknown as BackendSrv);
  mockGetFeatureFlagClient.mockReturnValue({ getBooleanValue: getBooleanValueFn } as unknown as ReturnType<
    typeof getFeatureFlagClient
  >);
});

beforeEach(() => {
  postFn.mockReset();
  putFn.mockReset();
  patchFn.mockReset();
  deleteFn.mockReset();
  getFn.mockReset();
  mockIsAnnotationApiAvailable.mockReset();
  getBooleanValueFn.mockReset();
});

describe('annotationServer with FE flag OFF', () => {
  beforeAll(() => {
    config.namespace = 'stack-1';
  });

  beforeEach(() => {
    stubFFEnabled(false);
  });

  it.each(['manual', 'alert'])('keeps mixed frame fields aligned when the %s event comes first', async (first) => {
    const manual = { time: 200, text: 'deploy', tags: ['release'] };
    const alert = {
      time: 100,
      text: 'threshold exceeded',
      alertId: 42,
      alertUID: 'rule-1',
      prevState: 'normal',
      newState: 'alerting',
      data: { value: 95 },
    };
    const events = first === 'manual' ? [manual, alert] : [alert, manual];
    getFn.mockResolvedValue(events);

    const frame = await annotationServer().query({ dashboardUID: 'd' }, 'req-1');

    expect(frame.length).toBe(2);
    expect(frame.fields.some((field) => field.name === 'panelId')).toBe(false);
    const alertValues = (value: unknown) => (first === 'manual' ? [undefined, value] : [value, undefined]);
    expect(Object.fromEntries(frame.fields.map((field) => [field.name, field.values]))).toMatchObject({
      time: events.map((event) => event.time),
      text: events.map((event) => event.text),
      tags: first === 'manual' ? [manual.tags, undefined] : [undefined, manual.tags],
      alertId: alertValues(alert.alertId),
      alertUID: alertValues(alert.alertUID),
      prevState: alertValues(alert.prevState),
      newState: alertValues(alert.newState),
      data: alertValues(alert.data),
    });
  });

  it.each(['dashboard', 'panel'])(
    'keeps dashboard annotations visible when the %s event comes first',
    async (first) => {
      const dashboard = { time: 100, text: 'deploy' };
      const panel = { time: 200, text: 'restart', panelId: 2 };
      const dashboardFirst = first === 'dashboard';
      getFn.mockResolvedValue(dashboardFirst ? [dashboard, panel] : [panel, dashboard]);

      const frame = await annotationServer().query({ dashboardUID: 'd' }, 'req-1');

      expect(frame.fields.find((field) => field.name === 'panelId')?.values).toEqual(dashboardFirst ? [0, 2] : [2, 0]);
      expect(dashboard).not.toHaveProperty('panelId');
    }
  );

  it('returns an empty frame for an empty legacy response', async () => {
    getFn.mockResolvedValue([]);
    await expect(annotationServer().query({}, 'req-1')).resolves.toMatchObject({ length: 0, fields: [] });
  });

  it('save POSTs to legacy /api/annotations', async () => {
    await annotationServer().save({ time: 1, text: 'x', dashboardUID: 'd', panelId: 1 });
    expect(postFn).toHaveBeenCalledWith('/api/annotations', expect.objectContaining({ time: 1 }));
  });

  it('update PUTs to legacy /api/annotations/:id without the id in the body', async () => {
    await annotationServer().update({ id: '42', time: 1, text: 'x' });
    // the legacy backend reads the id from the path and rejects a string id in the body
    expect(putFn).toHaveBeenCalledWith('/api/annotations/42', { time: 1, text: 'x' });
  });

  it('delete DELETEs the legacy resource', async () => {
    await annotationServer().delete({ id: '42' });
    expect(deleteFn).toHaveBeenCalledWith('/api/annotations/42');
  });

  it('tags reads from legacy /api/annotations/tags', async () => {
    getFn.mockResolvedValue({ result: { tags: [{ tag: 't', count: 2 }] } });
    const tags = await annotationServer().tags();
    expect(getFn).toHaveBeenCalledWith('/api/annotations/tags?limit=1000');
    expect(tags).toEqual([{ term: 't', count: 2 }]);
  });

  // Guards against the `TypeError: Cannot read properties of undefined (reading 'legacy')`
  // regression when callers pass the method as a detached callback, e.g.
  // `tagOptions={annotationServer().tags}` in TagFilter.
  it('tags works when passed as a detached callback (no `this` binding)', async () => {
    getFn.mockResolvedValue({ result: { tags: [{ tag: 't', count: 2 }] } });
    const detached = annotationServer().tags;
    await expect(detached()).resolves.toEqual([{ term: 't', count: 2 }]);
  });

  it('does not consult discovery when FE flag is off', async () => {
    await annotationServer().save({ time: 1, text: 'x', dashboardUID: 'd', panelId: 1 });
    expect(mockIsAnnotationApiAvailable).not.toHaveBeenCalled();
  });
});

describe('annotationServer falls back to legacy when API group is not available', () => {
  beforeAll(() => {
    config.namespace = 'stack-1';
  });

  beforeEach(() => {
    stubFFEnabled(true);
  });

  it('FE FF on, availability returns false → legacy', async () => {
    mockIsAnnotationApiAvailable.mockResolvedValue(false);
    await annotationServer().save({ time: 1, text: 'x', dashboardUID: 'd', panelId: 1 });
    expect(postFn).toHaveBeenCalledWith('/api/annotations', expect.objectContaining({ time: 1 }));
  });
});

describe('annotationServer with FE flag ON and API group available', () => {
  const baseURL = '/apis/annotation.grafana.app/v1beta1/namespaces/stack-1';

  beforeAll(() => {
    config.namespace = 'stack-1';
  });

  beforeEach(() => {
    stubFFEnabled(true);
    mockIsAnnotationApiAvailable.mockResolvedValue(true);
  });

  it('save POSTs to the k8s endpoint and includes spec.scopes', async () => {
    postFn.mockResolvedValue({});
    await annotationServer().save({ time: 1, text: 'x', dashboardUID: 'd', panelId: 1 }, ['scope-1', 'scope-2']);

    const [url, body] = postFn.mock.calls[0];
    expect(url).toBe(`${baseURL}/annotations`);
    expect(body.kind).toBe('Annotation');
    expect(body.spec.scopes).toEqual(['scope-1', 'scope-2']);
    expect(body.spec.dashboardUID).toBe('d');
    expect(body.spec.panelID).toBe(1);
  });

  it('update PATCHes the k8s resource with merge-patch+json and no preceding GET', async () => {
    patchFn.mockResolvedValue({});

    // Bare numeric id as returned by legacy /api/annotations
    await annotationServer().update({ id: '1', time: 2, text: 'new' }, ['scope-a']);

    expect(getFn).not.toHaveBeenCalled();
    expect(putFn).not.toHaveBeenCalled();

    const [patchUrl, body, opts] = patchFn.mock.calls[0];
    expect(patchUrl).toBe(`${baseURL}/annotations/a-1`);
    expect(body.spec.scopes).toEqual(['scope-a']);
    expect(body.spec.text).toBe('new');
    expect(opts.headers['Content-Type']).toBe('application/merge-patch+json');
  });

  it('delete DELETEs the k8s resource by metadata.name', async () => {
    deleteFn.mockResolvedValue({});
    await annotationServer().delete({ id: '1' });

    const [url, , opts] = deleteFn.mock.calls[0];
    expect(url).toBe(`${baseURL}/annotations/a-1`);
    expect(opts).toEqual({ showSuccessAlert: false });
  });

  it('tags hits the custom k8s /tags route and maps to {term,count}', async () => {
    getFn.mockResolvedValue({ tags: [{ tag: 'a', count: 3 }] });
    const tags = await annotationServer().tags();
    expect(getFn).toHaveBeenCalledWith(`${baseURL}/tags`, { limit: 1000 });
    expect(tags).toEqual([{ term: 'a', count: 3 }]);
  });

  it('query hits the k8s /search sub-resource and merges legacy alert annotations', async () => {
    getFn.mockImplementation((url: string) => {
      if (url === `${baseURL}/search`) {
        return Promise.resolve({
          kind: 'AnnotationList',
          apiVersion: 'annotation.grafana.app/v1beta1',
          metadata: {},
          items: [
            {
              apiVersion: 'annotation.grafana.app/v1beta1',
              kind: 'Annotation',
              metadata: { name: 'a-7', resourceVersion: '1', creationTimestamp: '' },
              spec: { text: 'deploy start', time: 100, dashboardUID: 'd' },
            },
            {
              apiVersion: 'annotation.grafana.app/v1beta1',
              kind: 'Annotation',
              metadata: { name: 'a-8', resourceVersion: '1', creationTimestamp: '' },
              spec: { text: 'deploy end', time: 400, dashboardUID: 'd', panelID: 2 },
            },
          ],
        });
      }
      if (url === '/api/annotations') {
        const rule = { dashboardUID: 'd', alertId: 42, alertUID: 'rule-1' };
        return Promise.resolve([
          { ...rule, id: 9, text: 'firing', time: 200, prevState: 'normal', newState: 'alerting' },
          { ...rule, id: 10, text: 'recovered', time: 300, prevState: 'alerting', newState: 'normal' },
        ]);
      }
      return Promise.resolve(null);
    });

    const frame = await annotationServer().query(
      { from: 1, to: 500, dashboardUID: 'd', limit: 100, matchAny: false, scopes: ['s-1'] },
      'req-1'
    );

    expect(getFn).toHaveBeenCalledWith(
      `${baseURL}/search`,
      { from: 1, to: 500, dashboardUID: 'd', limit: 100, tagsMatchAny: false, scope: ['s-1'] },
      'req-1'
    );
    expect(getFn).toHaveBeenCalledWith(
      '/api/annotations',
      { from: 1, to: 500, dashboardUID: 'd', limit: 100, matchAny: false, type: 'alert' },
      'req-1-alert'
    );
    expect(frame.length).toBe(4);
    expect(Object.fromEntries(frame.fields.map((field) => [field.name, field.values]))).toMatchObject({
      time: [100, 400, 200, 300],
      panelId: [0, 2, 0, 0],
      text: ['deploy start', 'deploy end', 'firing', 'recovered'],
      alertId: [undefined, undefined, 42, 42],
      alertUID: [undefined, undefined, 'rule-1', 'rule-1'],
      prevState: [undefined, undefined, 'normal', 'alerting'],
      newState: [undefined, undefined, 'alerting', 'normal'],
    });
  });

  it('query skips the alert fetch when caller explicitly filters to type=annotation', async () => {
    getFn.mockResolvedValue({ kind: 'AnnotationList', items: [] });
    const frame = await annotationServer().query({ from: 1, to: 2, dashboardUID: 'd', type: 'annotation' }, 'req-1');
    expect(frame).toMatchObject({ length: 0, fields: [] });

    expect(getFn).toHaveBeenCalledTimes(1);
    expect(getFn).toHaveBeenCalledWith(`${baseURL}/search`, expect.any(Object), 'req-1');
  });

  it('forAlert stays on the legacy /api/annotations endpoint', async () => {
    getFn.mockResolvedValue([]);
    await annotationServer().forAlert('alert-1');
    expect(getFn).toHaveBeenCalledWith('/api/annotations', { alertUID: 'alert-1' });
  });
});
