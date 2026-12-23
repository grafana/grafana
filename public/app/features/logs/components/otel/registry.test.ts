import { of, throwError } from 'rxjs';

const PLUGIN_ID = 'grafana-otelschemaregistry-app';
const LOOKUP_URL = '/apis/otelschemaregistry.ext.grafana.app/v0alpha1/namespaces/default/lookup';

type LookupResponse = Record<string, Array<{ name: string; namespace?: string }>>;

// The module keeps its cache at module level, so each test loads a fresh copy of it.
async function loadRegistry({
  enabled = true,
  fetch,
  get = jest.fn().mockResolvedValue({ type: 'app', enabled }),
}: {
  enabled?: boolean;
  fetch: jest.Mock;
  get?: jest.Mock;
}) {
  jest.resetModules();
  const { setBackendSrv } = await import('@grafana/runtime');

  setBackendSrv({ fetch, get } as unknown as Parameters<typeof setBackendSrv>[0]);

  return import('./registry');
}

function respondWith(attributes: LookupResponse) {
  return jest.fn().mockReturnValue(of({ data: { attributes } }));
}

describe('OTel schema registry namespaces', () => {
  it('looks up all names in one request and caches the namespace of each', async () => {
    const fetch = respondWith({
      k8s_pod_name: [{ name: 'k8s.pod.name', namespace: 'k8s' }],
      http_method: [{ name: 'http.request.method', namespace: 'http' }],
    });
    const { getRegistryNamespace, prefetchRegistryNamespaces } = await loadRegistry({ fetch });

    await prefetchRegistryNamespaces(['k8s_pod_name', 'http_method']);

    expect(fetch).toHaveBeenCalledTimes(1);
    expect(fetch).toHaveBeenCalledWith({
      url: LOOKUP_URL,
      method: 'POST',
      data: { attributes: ['k8s_pod_name', 'http_method'], fields: ['namespace'] },
      showErrorAlert: false,
    });
    expect(getRegistryNamespace('k8s_pod_name')).toBe('k8s');
    expect(getRegistryNamespace('http_method')).toBe('http');
  });

  it('reports null for names the registry has no definition for', async () => {
    const { getRegistryNamespace, prefetchRegistryNamespaces } = await loadRegistry({
      fetch: respondWith({ custom_label: [] }),
    });

    await prefetchRegistryNamespaces(['custom_label']);

    expect(getRegistryNamespace('custom_label')).toBeNull();
  });

  it('reports null when candidates of different namespaces match the name', async () => {
    const { getRegistryNamespace, prefetchRegistryNamespaces } = await loadRegistry({
      fetch: respondWith({
        ambiguous: [
          { name: 'a.ambiguous', namespace: 'a' },
          { name: 'b.ambiguous', namespace: 'b' },
        ],
      }),
    });

    await prefetchRegistryNamespaces(['ambiguous']);

    expect(getRegistryNamespace('ambiguous')).toBeNull();
  });

  it('reports a namespace when several candidates agree on it', async () => {
    const { getRegistryNamespace, prefetchRegistryNamespaces } = await loadRegistry({
      fetch: respondWith({
        http_status_code: [
          { name: 'http.response.status_code', namespace: 'http' },
          { name: 'http.status_code', namespace: 'http' },
        ],
      }),
    });

    await prefetchRegistryNamespaces(['http_status_code']);

    expect(getRegistryNamespace('http_status_code')).toBe('http');
  });

  it('does not ask again for names it already has, and only asks for the new ones', async () => {
    const fetch = jest
      .fn()
      .mockReturnValueOnce(of({ data: { attributes: { k8s_pod_name: [{ name: 'k8s.pod.name', namespace: 'k8s' }] } } }))
      .mockReturnValueOnce(of({ data: { attributes: { db_system: [{ name: 'db.system', namespace: 'db' }] } } }));
    const { getRegistryNamespace, prefetchRegistryNamespaces } = await loadRegistry({ fetch });

    await prefetchRegistryNamespaces(['k8s_pod_name']);
    await prefetchRegistryNamespaces(['k8s_pod_name', 'db_system']);

    expect(fetch).toHaveBeenCalledTimes(2);
    expect(fetch.mock.calls[1][0].data.attributes).toEqual(['db_system']);
    expect(getRegistryNamespace('db_system')).toBe('db');
  });

  it('deduplicates the names it sends', async () => {
    const fetch = respondWith({ k8s_pod_name: [{ name: 'k8s.pod.name', namespace: 'k8s' }] });
    const { prefetchRegistryNamespaces } = await loadRegistry({ fetch });

    await prefetchRegistryNamespaces(['k8s_pod_name', 'k8s_pod_name']);

    expect(fetch.mock.calls[0][0].data.attributes).toEqual(['k8s_pod_name']);
  });

  it('has no namespace for names before they are looked up', async () => {
    const { getRegistryNamespace } = await loadRegistry({ fetch: respondWith({}) });

    expect(getRegistryNamespace('k8s_pod_name')).toBeUndefined();
  });

  it('checks the plugin settings of the schema registry app once for all lookups', async () => {
    const get = jest.fn().mockResolvedValue({ type: 'app', enabled: true });
    const fetch = respondWith({ k8s_pod_name: [{ name: 'k8s.pod.name', namespace: 'k8s' }] });
    const { prefetchRegistryNamespaces } = await loadRegistry({ fetch, get });

    await prefetchRegistryNamespaces(['k8s_pod_name']);
    await prefetchRegistryNamespaces(['db_system']);

    expect(get).toHaveBeenCalledTimes(1);
    expect(get.mock.calls[0][0]).toBe(`/api/plugins/${PLUGIN_ID}/settings`);
    expect(fetch).toHaveBeenCalledTimes(2);
  });

  it('makes no request when the plugin is installed but disabled', async () => {
    const fetch = respondWith({});
    const { getRegistryNamespace, prefetchRegistryNamespaces } = await loadRegistry({ enabled: false, fetch });

    await prefetchRegistryNamespaces(['k8s_pod_name']);

    expect(fetch).not.toHaveBeenCalled();
    expect(getRegistryNamespace('k8s_pod_name')).toBeUndefined();
  });

  it('makes no request when the plugin settings cannot be read', async () => {
    const fetch = respondWith({});
    const get = jest.fn().mockRejectedValue({ status: 403, data: {} });
    const { getRegistryNamespace, prefetchRegistryNamespaces } = await loadRegistry({ fetch, get });

    await prefetchRegistryNamespaces(['k8s_pod_name']);

    expect(fetch).not.toHaveBeenCalled();
    expect(getRegistryNamespace('k8s_pod_name')).toBeUndefined();
  });

  it('leaves names without a namespace when the lookup fails and does not retry them', async () => {
    const fetch = jest.fn().mockReturnValue(throwError(() => new Error('request too large')));
    const { getRegistryNamespace, prefetchRegistryNamespaces } = await loadRegistry({ fetch });

    await prefetchRegistryNamespaces(['k8s_pod_name']);
    await prefetchRegistryNamespaces(['k8s_pod_name']);

    expect(getRegistryNamespace('k8s_pod_name')).toBeUndefined();
    expect(fetch).toHaveBeenCalledTimes(1);
  });

  it('does not request names that are still being looked up', async () => {
    const fetch = respondWith({ k8s_pod_name: [{ name: 'k8s.pod.name', namespace: 'k8s' }] });
    const { getRegistryNamespace, prefetchRegistryNamespaces } = await loadRegistry({ fetch });

    await Promise.all([prefetchRegistryNamespaces(['k8s_pod_name']), prefetchRegistryNamespaces(['k8s_pod_name'])]);

    expect(fetch).toHaveBeenCalledTimes(1);
    expect(getRegistryNamespace('k8s_pod_name')).toBe('k8s');
  });
});
