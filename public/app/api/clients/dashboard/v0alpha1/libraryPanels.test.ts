import { type Observable, of, throwError } from 'rxjs';

import { type CurrentUserDTO, OrgRole } from '@grafana/data';
import {
  type BackendSrv,
  type BackendSrvRequest,
  config,
  invalidateAPIDiscovery,
  setBackendSrv,
} from '@grafana/runtime';
import { FlagKeys, setAPIDiscoveryForTesting } from '@grafana/runtime/internal';
import { mockLogger, setTestFlags } from '@grafana/test-utils/unstable';
import { ManagerKind } from 'app/features/apiserver/types';

import {
  isK8sLibraryPanelsClientEnabled,
  k8sResourceToLegacyDTO,
  k8sResourceToLegacyModel,
  legacyModelToSpecAndStatus,
  libraryPanelsK8sClient,
  type LibraryPanelResource,
} from './libraryPanels';

jest.mock('app/api/utils', () => ({
  getAPIBaseURL: (group: string, version: string) => `/apis/${group}/${version}`,
  getAPINamespace: () => 'default',
}));

function makeResource(overrides: Partial<LibraryPanelResource> = {}): LibraryPanelResource {
  return {
    apiVersion: 'dashboard.grafana.app/v0alpha1',
    kind: 'LibraryPanel',
    metadata: {
      name: 'panel-uid',
      resourceVersion: '1',
      generation: 3,
      creationTimestamp: '2024-01-01T00:00:00Z',
      annotations: {
        'grafana.app/folder': 'folder-uid',
        'grafana.app/updatedTimestamp': '2024-02-02T00:00:00Z',
      },
    },
    spec: {
      type: 'timeseries',
      title: 'My library panel',
      panelTitle: 'Panel display title',
      description: 'A description',
      options: { hello: 'options' },
      fieldConfig: { defaults: {} },
    },
    status: {
      missing: { transformations: [{ id: 'reduce' }], maxDataPoints: 100 },
    },
    ...overrides,
  };
}

describe('legacyModelToSpecAndStatus', () => {
  it('maps the model title to panelTitle and the name to title', () => {
    const { spec } = legacyModelToSpecAndStatus('My library panel', {
      type: 'timeseries',
      title: 'Panel display title',
    });

    expect(spec.title).toBe('My library panel');
    expect(spec.panelTitle).toBe('Panel display title');
    expect(spec.type).toBe('timeseries');
  });

  it('keeps model properties without a typed spec field in status.missing', () => {
    const { spec, status } = legacyModelToSpecAndStatus('name', {
      type: 'timeseries',
      title: 'title',
      options: { a: 1 },
      fieldConfig: { defaults: {} },
      gridPos: { x: 0, y: 0, w: 12, h: 8 },
      links: [{ title: 'link' }],
      transparent: true,
      id: 4,
      libraryPanel: { uid: 'x', name: 'name' },
      transformations: [{ id: 'reduce' }],
      maxDataPoints: 100,
    });

    expect(status.missing).toEqual({ transformations: [{ id: 'reduce' }], maxDataPoints: 100 });
    expect(spec.gridPos).toEqual({ x: 0, y: 0, w: 12, h: 8 });
  });

  it('does not retain typed values in status.missing after they are cleared', () => {
    const { spec, status } = legacyModelToSpecAndStatus('name', {
      type: 'timeseries',
      title: 'title',
      links: [{ title: 'link' }],
      transparent: true,
    });

    spec.links = undefined;
    spec.transparent = false;

    expect(k8sResourceToLegacyModel(makeResource({ spec, status }))).not.toMatchObject({
      links: expect.anything(),
      transparent: expect.anything(),
    });
  });
});

describe('k8sResourceToLegacyModel', () => {
  it('rebuilds the legacy model including properties preserved in status.missing', () => {
    const model = k8sResourceToLegacyModel(makeResource());

    expect(model).toEqual({
      type: 'timeseries',
      title: 'Panel display title',
      description: 'A description',
      options: { hello: 'options' },
      fieldConfig: { defaults: {} },
      transformations: [{ id: 'reduce' }],
      maxDataPoints: 100,
    });
  });

  it('round trips with legacyModelToSpecAndStatus', () => {
    const original = {
      type: 'timeseries',
      title: 'Panel display title',
      description: 'A description',
      options: { hello: 'options' },
      fieldConfig: { defaults: {} },
      transparent: true,
      transformations: [{ id: 'reduce' }],
    };

    const { spec, status } = legacyModelToSpecAndStatus('My library panel', original);
    const rebuilt = k8sResourceToLegacyModel(makeResource({ spec, status }));

    expect(rebuilt).toEqual(original);
  });
});

describe('k8sResourceToLegacyDTO', () => {
  it('maps k8s metadata onto the legacy DTO shape', () => {
    const dto = k8sResourceToLegacyDTO(makeResource(), { folderName: 'My folder', connectedDashboards: 2 });

    expect(dto.uid).toBe('panel-uid');
    expect(dto.name).toBe('My library panel');
    expect(dto.type).toBe('timeseries');
    expect(dto.description).toBe('A description');
    expect(dto.folderUid).toBe('folder-uid');
    expect(dto.version).toBe(3);
    expect(dto.meta).toMatchObject({
      folderName: 'My folder',
      folderUid: 'folder-uid',
      connectedDashboards: 2,
      created: '2024-01-01T00:00:00Z',
      updated: '2024-02-02T00:00:00Z',
    });
  });

  it('falls back to the creation timestamp when never updated', () => {
    const resource = makeResource();
    delete resource.metadata.annotations!['grafana.app/updatedTimestamp'];

    const dto = k8sResourceToLegacyDTO(resource);

    expect(dto.meta?.updated).toBe('2024-01-01T00:00:00Z');
  });

  it('uses the legacy root folder name for root-level panels', () => {
    const resource = makeResource();
    resource.metadata.annotations!['grafana.app/folder'] = 'general';

    const dto = k8sResourceToLegacyDTO(resource);

    expect(dto.meta?.folderName).toBe('General');
    expect(dto.meta?.folderUid).toBe('');
  });
});

describe('libraryPanelsK8sClient request options', () => {
  const fetch = jest.fn();
  const get = jest.fn();
  const post = jest.fn();
  const put = jest.fn();

  beforeEach(() => {
    jest.clearAllMocks();
    setBackendSrv({ fetch, get, post, put } as unknown as BackendSrv);
  });

  it('forwards the abort signal through pagination and folder resolution', async () => {
    const rootResource = makeResource();
    delete rootResource.metadata.annotations!['grafana.app/folder'];
    const folderResource = makeResource({
      metadata: {
        ...makeResource().metadata,
        name: 'second-panel',
      },
    });
    fetch.mockImplementation(({ url, params }) => {
      if (url.endsWith('/librarypanels') && !params?.continue) {
        return of({
          data: { metadata: { resourceVersion: '1', continue: 'next' }, items: [rootResource] },
        });
      }
      if (url.endsWith('/librarypanels')) {
        return of({
          data: { metadata: { resourceVersion: '1' }, items: [folderResource] },
        });
      }
      if (url.endsWith('/folders/folder-uid')) {
        return of({ data: { spec: { title: 'Folder' } } });
      }
      throw new Error(`Unexpected URL: ${url}`);
    });
    const controller = new AbortController();

    const result = await libraryPanelsK8sClient.list({ signal: controller.signal });

    expect(result.elements).toHaveLength(2);
    expect(fetch).toHaveBeenCalledTimes(3);
    expect(fetch.mock.calls.map(([options]) => options)).toEqual(
      expect.arrayContaining([
        expect.objectContaining({
          url: expect.stringMatching(/\/librarypanels$/),
          abortSignal: controller.signal,
          showErrorAlert: false,
        }),
        expect.objectContaining({
          url: expect.stringMatching(/\/folders\/folder-uid$/),
          abortSignal: controller.signal,
          showErrorAlert: false,
        }),
      ])
    );
  });

  it('suppresses get alerts when the caller handles errors', async () => {
    const resource = makeResource();
    resource.metadata.annotations!['grafana.app/createdBy'] = 'user:abc';
    fetch.mockReturnValue(of({ data: resource }));
    get.mockResolvedValue({ result: [] });

    await libraryPanelsK8sClient.get('panel-uid', true);

    expect(fetch).toHaveBeenCalledWith(expect.objectContaining({ showSuccessAlert: false, showErrorAlert: false }));
    expect(fetch).toHaveBeenCalledWith(
      expect.objectContaining({ url: expect.stringMatching(/\/folders\/folder-uid$/), showErrorAlert: false })
    );
    expect(fetch).toHaveBeenCalledWith(
      expect.objectContaining({
        url: expect.stringMatching(/iam\.grafana\.app\/v0alpha1\/display$/),
        showErrorAlert: false,
      })
    );
    expect(fetch).toHaveBeenCalledWith(
      expect.objectContaining({
        url: '/api/library-elements/panel-uid/connections',
        showErrorAlert: false,
      })
    );
  });

  it('does not attribute an unresolved distinct update to the creator', async () => {
    const resource = makeResource();
    resource.metadata.annotations!['grafana.app/createdBy'] = 'user:creator';
    resource.metadata.annotations!['grafana.app/updatedBy'] = 'user:updater';
    fetch.mockImplementation(({ url }) => {
      if (url.endsWith('/librarypanels/panel-uid')) {
        return of({ data: resource });
      }
      if (url.endsWith('/folders/folder-uid')) {
        return of({ data: { spec: { title: 'Folder' } } });
      }
      if (url.includes('iam.grafana.app/v0alpha1/display')) {
        return of({
          data: {
            display: [
              {
                displayName: 'Creator',
                identity: { type: 'user', name: 'creator' },
              },
            ],
          },
        });
      }
      if (url === '/api/library-elements/panel-uid/connections') {
        return of({ data: { result: [] } });
      }
      throw new Error(`Unexpected URL: ${url}`);
    });

    const result = await libraryPanelsK8sClient.get('panel-uid');

    expect(result.meta?.createdBy.name).toBe('Creator');
    expect(result.meta?.updatedBy).toEqual({ avatarUrl: '', id: 0, name: '' });
  });

  it('resolves a legacy numeric user key through the IAM internal ID', async () => {
    const resource = makeResource();
    resource.metadata.annotations!['grafana.app/createdBy'] = 'user:1';
    fetch.mockImplementation(({ url }) => {
      if (url.endsWith('/librarypanels/panel-uid')) {
        return of({ data: resource });
      }
      if (url.endsWith('/folders/folder-uid')) {
        return of({ data: { spec: { title: 'Folder' } } });
      }
      if (url.includes('iam.grafana.app/v0alpha1/display')) {
        return of({
          data: {
            display: [
              {
                displayName: 'Creator',
                identity: { type: 'user', name: 'creator-uid' },
                internalId: 1,
              },
            ],
          },
        });
      }
      if (url === '/api/library-elements/panel-uid/connections') {
        return of({ data: { result: [] } });
      }
      throw new Error(`Unexpected URL: ${url}`);
    });

    const result = await libraryPanelsK8sClient.get('panel-uid');

    expect(result.meta?.createdBy).toEqual({ avatarUrl: '', id: 1, name: 'Creator' });
  });

  it('returns a successful create when best-effort enrichment fails', async () => {
    const resource = makeResource();
    resource.metadata.annotations!['grafana.app/createdBy'] = 'user:creator';
    post.mockResolvedValue(resource);
    fetch.mockImplementation(() => {
      throw new Error('enrichment unavailable');
    });

    const result = await libraryPanelsK8sClient.create('My library panel', resource.spec, 'folder-uid');

    expect(result.uid).toBe('panel-uid');
    expect(fetch).toHaveBeenCalledTimes(3);
  });

  it('uses the canonical root folder annotation when creating in General', async () => {
    const resource = makeResource();
    resource.metadata.annotations!['grafana.app/folder'] = 'general';
    post.mockResolvedValue(resource);
    fetch.mockImplementation(() => {
      throw new Error('enrichment unavailable');
    });

    await libraryPanelsK8sClient.create('My library panel', resource.spec, '');

    expect(post).toHaveBeenCalledWith(
      expect.any(String),
      expect.objectContaining({
        metadata: expect.objectContaining({
          annotations: expect.objectContaining({ 'grafana.app/folder': 'general' }),
        }),
      }),
      expect.any(Object)
    );
  });

  it('does not match root panels by the synthetic General folder name', async () => {
    const resource = makeResource();
    resource.metadata.annotations!['grafana.app/folder'] = 'general';
    fetch.mockReturnValue(
      of({
        data: { metadata: { resourceVersion: '1' }, items: [resource] },
      })
    );

    const result = await libraryPanelsK8sClient.list({ searchString: 'general' });

    expect(result.totalCount).toBe(0);
    expect(result.elements).toEqual([]);
    expect(fetch).toHaveBeenCalledTimes(1);
  });

  it('normalizes page zero to the first page', async () => {
    const resource = makeResource();
    delete resource.metadata.annotations!['grafana.app/folder'];
    fetch.mockReturnValue(
      of({
        data: { metadata: { resourceVersion: '1' }, items: [resource] },
      })
    );

    const result = await libraryPanelsK8sClient.list({ page: 0 });

    expect(result.page).toBe(1);
    expect(result.elements).toHaveLength(1);
  });

  it('normalizes invalid page sizes to the legacy default', async () => {
    const resource = makeResource();
    delete resource.metadata.annotations!['grafana.app/folder'];
    fetch.mockReturnValue(
      of({
        data: { metadata: { resourceVersion: '1' }, items: [resource] },
      })
    );

    const result = await libraryPanelsK8sClient.list({ perPage: -1 });

    expect(result.perPage).toBe(100);
    expect(result.elements).toHaveLength(1);
  });

  it('uses the current resource version when updating', async () => {
    const resource = makeResource({
      metadata: {
        ...makeResource().metadata,
        resourceVersion: '42',
        annotations: {
          ...makeResource().metadata.annotations,
          'grafana.app/managedBy': ManagerKind.Repo,
          'grafana.app/managerId': 'library-panels-repo',
        },
      },
    });
    get.mockImplementation((url: string) =>
      url.startsWith('/apis/') ? Promise.resolve(resource) : Promise.resolve({ result: [] })
    );
    put.mockResolvedValue(resource);
    fetch.mockReturnValue(of({ data: resource }));

    await libraryPanelsK8sClient.update('panel-uid', 'Updated name', resource.spec, 3, '');

    expect(put).toHaveBeenCalledWith(
      expect.stringMatching(/\/librarypanels\/panel-uid$/),
      expect.objectContaining({
        metadata: expect.objectContaining({
          generation: 3,
          resourceVersion: '42',
          annotations: expect.objectContaining({
            'grafana.app/managedBy': 'repo',
            'grafana.app/managerId': 'library-panels-repo',
          }),
        }),
      }),
      { params: undefined }
    );
    expect(put.mock.calls[0][1].metadata.annotations['grafana.app/folder']).toBe('general');
  });

  it('returns a successful update when best-effort enrichment fails', async () => {
    const resource = makeResource();
    resource.metadata.annotations!['grafana.app/createdBy'] = 'user:creator';
    get.mockResolvedValue(resource);
    put.mockResolvedValue(resource);
    fetch.mockImplementation(() => {
      throw new Error('enrichment unavailable');
    });

    const result = await libraryPanelsK8sClient.update('panel-uid', 'Updated name', resource.spec, 3);

    expect(result.uid).toBe('panel-uid');
    expect(fetch).toHaveBeenCalledTimes(3);
  });

  it('rejects an update when the legacy version is stale', async () => {
    const resource = makeResource({
      metadata: {
        ...makeResource().metadata,
        generation: 4,
      },
    });
    get.mockResolvedValue(resource);

    await expect(libraryPanelsK8sClient.update('panel-uid', 'Updated name', resource.spec, 3)).rejects.toMatchObject({
      status: 412,
      statusText: 'Precondition Failed',
      data: { message: 'the library element has been changed by someone else' },
    });
    expect(put).not.toHaveBeenCalled();
  });
});

describe('isK8sLibraryPanelsClientEnabled', () => {
  const originalUser = config.bootData.user;
  const resourceListUrl = '/apis/dashboard.grafana.app/v0alpha1';
  const fetch = jest.fn<Observable<{ data: unknown }>, [BackendSrvRequest]>();
  const allVerbs = ['get', 'list', 'create', 'update', 'delete', 'patch', 'watch'];

  function serveResources(...resources: Array<{ name: string; verbs: string[] }>) {
    fetch.mockImplementation(({ url }) =>
      url === resourceListUrl
        ? of({
            data: { resources: resources.map((resource) => ({ ...resource, kind: 'LibraryPanel', namespaced: true })) },
          })
        : throwError(() => new Error(`Unexpected URL: ${url}`))
    );
  }

  function resourceListRequests() {
    return fetch.mock.calls.filter(([request]) => request.url === resourceListUrl).length;
  }

  beforeEach(() => {
    jest.clearAllMocks();
    // eslint-disable-next-line @typescript-eslint/consistent-type-assertions
    config.bootData.user = { isSignedIn: true, orgRole: OrgRole.Viewer } as CurrentUserDTO;
    setBackendSrv({ fetch } as unknown as BackendSrv);
    mockLogger('grafana/runtime.apis.discovery');
    setTestFlags({ [FlagKeys.LibraryelementsKubernetesLibraryPanels]: true });
    setAPIDiscoveryForTesting([
      { group: 'dashboard.grafana.app', versions: ['v1beta1', 'v0alpha1'], preferredVersion: 'v1beta1' },
    ]);
  });

  afterEach(() => {
    invalidateAPIDiscovery();
    setTestFlags({});
  });

  afterAll(() => {
    config.bootData.user = originalUser;
  });

  it('is enabled when librarypanels supports get, list, create, update and delete', async () => {
    serveResources({ name: 'librarypanels', verbs: allVerbs });

    await expect(isK8sLibraryPanelsClientEnabled()).resolves.toBe(true);
  });

  it('is disabled when librarypanels does not support delete', async () => {
    serveResources({ name: 'librarypanels', verbs: ['get', 'list', 'create', 'update', 'patch', 'watch'] });

    await expect(isK8sLibraryPanelsClientEnabled()).resolves.toBe(false);
    expect(resourceListRequests()).toBe(1);
  });

  it('is disabled when dashboard.grafana.app/v0alpha1 does not serve librarypanels', async () => {
    serveResources({ name: 'dashboards', verbs: allVerbs });

    await expect(isK8sLibraryPanelsClientEnabled()).resolves.toBe(false);
    expect(resourceListRequests()).toBe(1);
  });

  it('is disabled without requesting resources when dashboard.grafana.app/v0alpha1 is not served', async () => {
    setAPIDiscoveryForTesting([{ group: 'dashboard.grafana.app', versions: ['v1beta1'], preferredVersion: 'v1beta1' }]);
    serveResources({ name: 'librarypanels', verbs: allVerbs });

    await expect(isK8sLibraryPanelsClientEnabled()).resolves.toBe(false);
    expect(fetch).not.toHaveBeenCalled();
  });

  it('is disabled while discovery cannot answer, and asks again on the next call', async () => {
    fetch.mockReturnValueOnce(throwError(() => ({ status: 500, data: {}, config: { url: resourceListUrl } })));
    await expect(isK8sLibraryPanelsClientEnabled()).resolves.toBe(false);

    serveResources({ name: 'librarypanels', verbs: allVerbs });
    await expect(isK8sLibraryPanelsClientEnabled()).resolves.toBe(true);
    expect(resourceListRequests()).toBe(2);
  });

  it('is disabled without asking discovery when the feature flag is off', async () => {
    setTestFlags({});
    serveResources({ name: 'librarypanels', verbs: allVerbs });

    await expect(isK8sLibraryPanelsClientEnabled()).resolves.toBe(false);
    expect(fetch).not.toHaveBeenCalled();
  });
});
