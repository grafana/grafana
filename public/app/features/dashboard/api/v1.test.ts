import { type GrafanaConfig, locationUtil } from '@grafana/data';
import { getCombinedFolder } from 'app/api/clients/folder/v1beta1/hooks';
import { backendSrv } from 'app/core/services/backend_srv';
import {
  AnnoKeyFolder,
  AnnoKeyGrantPermissions,
  AnnoKeyManagerAllowsEdits,
  AnnoKeyManagerKind,
  AnnoKeyMessage,
  AnnoKeySourcePath,
  AnnoReloadOnParamsChange,
  LabelKeyLifecycle,
  LifecycleDraft,
  ManagerKind,
} from 'app/features/apiserver/types';
import { registerDraftDashboardExtension } from 'app/features/dashboard-scene/saving/enterprise-components/DraftDashboardExtension';
import { DashboardInteractions } from 'app/features/dashboard-scene/utils/interactions';
import { type DashboardDataDTO } from 'app/types/dashboard';

import { type DashboardWithAccessInfo } from './types';
import { K8sDashboardAPI } from './v1';
jest.mock('app/api/clients/folder/v1beta1/hooks', () =>
  jest
    .requireActual('test/helpers/partialMock')
    .partialMock(jest.requireActual('app/api/clients/folder/v1beta1/hooks'), {
      getCombinedFolder: jest.fn((...args) =>
        jest.requireActual('app/api/clients/folder/v1beta1/hooks').getCombinedFolder(...args)
      ),
    })
);

const mockDashboardDto: DashboardWithAccessInfo<DashboardDataDTO> = {
  kind: 'DashboardWithAccessInfo',
  apiVersion: 'v1beta1',

  metadata: {
    name: 'dash-uid',
    resourceVersion: '1',
    creationTimestamp: '1',
    annotations: {},
    generation: 1,
  },
  spec: {
    title: 'test',
    // V1 API doesn't return the uid or version in the spec
    // setting it as empty string here because it's required in DashboardDataDTO
    uid: '',
    schemaVersion: 0,
  },
  access: {
    slug: 'test',
  },
};

const saveDashboardResponse = {
  kind: 'Dashboard',
  apiVersion: 'dashboard.grafana.app/v1alpha1',
  metadata: {
    name: 'adh59cn',
    namespace: 'default',
    uid: '7970c819-9fa9-469e-8f8b-ba540110d81e',
    resourceVersion: '26830000001',
    generation: 1,
    creationTimestamp: '2025-01-08T15:45:54Z',
    labels: {
      'grafana.app/deprecatedInternalID': '2683',
    },
    annotations: {
      'grafana.app/createdBy': 'user:u000000001',
      'grafana.app/saved-from-ui': 'Grafana v11.5.0-pre (79cd8ac894)',
    },
  },
  spec: {
    annotations: {
      list: [
        {
          builtIn: 1,
          datasource: {
            type: 'grafana',
            uid: '-- Grafana --',
          },
          enable: true,
          hide: true,
          iconColor: 'rgba(0, 211, 255, 1)',
          name: 'Annotations \u0026 Alerts',
          type: 'dashboard',
        },
      ],
    },
    description: '',
    editable: true,
    fiscalYearStartMonth: 0,
    graphTooltip: 0,
    id: null,
    links: [],
    panels: [],
    preload: false,
    refresh: '',
    schemaVersion: 40,
    tags: [],
    templating: {
      list: [],
    },
    time: {
      from: 'now-6h',
      to: 'now',
    },
    timepicker: {},
    timezone: 'browser',
    title: 'New dashboard saved',
    uid: '',
    version: 0,
    weekStart: '',
  },
};

const mockGet = jest.fn().mockResolvedValue(mockDashboardDto);
const mockPost = jest.fn().mockResolvedValue(saveDashboardResponse);
const mockPut = jest.fn().mockResolvedValue(saveDashboardResponse);
const mockPatch = jest.fn().mockResolvedValue(saveDashboardResponse);

jest.mock('@grafana/runtime', () => ({
  ...jest.requireActual('@grafana/runtime'),
  getBackendSrv: () => ({
    get: mockGet,
    put: mockPut,
    patch: mockPatch,
    post: mockPost,
  }),
  config: {
    ...jest.requireActual('@grafana/runtime').config,
    buildInfo: {
      version: '11.5.0-test-version-string',
      versionString: 'Grafana v11.5.0',
    },
  },
}));

jest.mock('app/features/live/dashboard/dashboardWatcher', () => ({
  ignoreNextSave: jest.fn(),
}));

describe('v1 dashboard API', () => {
  beforeEach(() => {
    jest.clearAllMocks();
  });

  it('should provide folder annotations', async () => {
    mockGet.mockResolvedValueOnce({
      ...mockDashboardDto,
      metadata: {
        ...mockDashboardDto.metadata,
        annotations: { [AnnoKeyFolder]: 'new-folder' },
      },
    });

    jest.mocked(getCombinedFolder).mockResolvedValueOnce({
      id: 1,
      uid: 'new-folder',
      title: 'New Folder',
      url: '/folder/url',
      canAdmin: true,
      canDelete: true,
      canEdit: true,
      canSave: true,
      created: '',
      createdBy: '',
      hasAcl: false,
      updated: '',
      updatedBy: '',
    });

    const api = new K8sDashboardAPI();
    const result = await api.getDashboardDTO('test');
    expect(result.meta.slug).toBe('test');
    expect(result.meta.isFolder).toBe(false);
    expect(result.meta.folderId).toBe(1);
    expect(result.meta.folderTitle).toBe('New Folder');
    expect(result.meta.folderUrl).toBe('/folder/url');
    expect(result.meta.folderUid).toBe('new-folder');
  });

  it('should correctly set uid and version in the spec', async () => {
    const api = new K8sDashboardAPI();
    // we are fetching the mockDashboardDTO, which doesn't have a uid or version
    // and this is expected because V1 API doesn't return the uid or version in the spec
    // however, we need these fields to be set in the dashboard object to avoid creating duplicates when editing an existing dashboard
    // getDashboardDTO should set the uid and version from the metadata.name (uid) and metadata.generation (version)
    const result = await api.getDashboardDTO('dash-uid');
    expect(result.dashboard.uid).toBe('dash-uid');
    expect(result.dashboard.version).toBe(1);
  });

  it('throws an error if folder service returns an error other than 403', async () => {
    mockGet.mockResolvedValueOnce({
      ...mockDashboardDto,
      metadata: {
        ...mockDashboardDto.metadata,
        annotations: { [AnnoKeyFolder]: 'new-folder' },
      },
    });
    jest.mocked(getCombinedFolder).mockRejectedValueOnce({ message: 'folder not found', status: 'not-found' });

    const api = new K8sDashboardAPI();
    await expect(api.getDashboardDTO('test')).rejects.toThrow('Failed to load folder');
  });

  it('should not throw an error if folder is not found and user has access to dashboard but not to folder', async () => {
    mockGet.mockResolvedValueOnce({
      ...mockDashboardDto,
      metadata: { ...mockDashboardDto.metadata, annotations: { [AnnoKeyFolder]: 'new-folder' } },
    });
    jest.mocked(getCombinedFolder).mockRejectedValueOnce({ message: 'folder not found', status: 403 });

    const api = new K8sDashboardAPI();
    const dashboardDTO = await api.getDashboardDTO('test');
    expect(dashboardDTO.dashboard).toMatchObject({
      schemaVersion: 0,
      title: 'test',
      uid: 'dash-uid',
      version: 1,
    });
    // we still want to save the folder uid so that we can properly handle disabling the folder picker in Settings -> General
    expect(dashboardDTO.meta.folderUid).toBe('new-folder');
    expect(dashboardDTO.meta.folderTitle).toBeUndefined();
    expect(dashboardDTO.meta.folderUrl).toBeUndefined();
    expect(dashboardDTO.meta.folderId).toBeUndefined();
  });

  it('should set reloadOnParamsChange to true if AnnoReloadOnParamsChange is present', async () => {
    mockGet.mockResolvedValueOnce({
      ...mockDashboardDto,
      metadata: { ...mockDashboardDto.metadata, annotations: { [AnnoReloadOnParamsChange]: true } },
    });

    const api = new K8sDashboardAPI();
    const result = await api.getDashboardDTO('test');
    expect(result.meta.reloadOnParamsChange).toBe(true);
  });

  describe('managed/provisioned dashboards', () => {
    it('should not mark dashboard as provisioned when manager allows UI edits', async () => {
      mockGet.mockResolvedValueOnce({
        ...mockDashboardDto,
        metadata: {
          ...mockDashboardDto.metadata,
          annotations: {
            [AnnoKeyManagerKind]: ManagerKind.Terraform,
            [AnnoKeyManagerAllowsEdits]: 'true',
            [AnnoKeySourcePath]: 'dashboards/test.json',
          },
        },
      });

      const api = new K8sDashboardAPI();
      const result = await api.getDashboardDTO('test');
      expect(result.meta.provisioned).toBe(false);
      expect(result.meta.provisionedExternalId).toBe('dashboards/test.json');
    });

    it('should mark dashboard as provisioned when manager does not allow UI edits', async () => {
      mockGet.mockResolvedValueOnce({
        ...mockDashboardDto,
        metadata: {
          ...mockDashboardDto.metadata,
          annotations: {
            [AnnoKeyManagerKind]: ManagerKind.Terraform,
            [AnnoKeySourcePath]: 'dashboards/test.json',
          },
        },
      });

      const api = new K8sDashboardAPI();
      const result = await api.getDashboardDTO('test');
      expect(result.meta.provisioned).toBe(true);
      expect(result.meta.provisionedExternalId).toBe('dashboards/test.json');
    });

    it('should not mark repository-managed dashboard as provisioned (locked)', async () => {
      mockGet.mockResolvedValueOnce({
        ...mockDashboardDto,
        metadata: {
          ...mockDashboardDto.metadata,
          annotations: {
            [AnnoKeyManagerKind]: ManagerKind.Repo,
            [AnnoKeySourcePath]: 'dashboards/test.json',
          },
        },
      });

      const api = new K8sDashboardAPI();
      const result = await api.getDashboardDTO('test');
      expect(result.meta.provisioned).toBe(false);
      expect(result.meta.provisionedExternalId).toBe('dashboards/test.json');
    });
  });

  describe('saveDashboard', () => {
    beforeEach(() => {
      locationUtil.initialize({
        config: {
          appSubUrl: '',
        } as GrafanaConfig,
        getTimeRangeForUrl: jest.fn(),
        getVariablesUrlParams: jest.fn(),
      });
    });

    describe('saving a existing dashboard', () => {
      // TODO: unskip once slug implemented in response
      it.skip('should provide dashboard URL', async () => {
        const api = new K8sDashboardAPI();
        const result = await api.saveDashboard({
          dashboard: {
            title: 'Existing dashboard',
            uid: 'adh59cn',
            schemaVersion: 0,
          },
          message: 'test',
          overwrite: false,
          folderUid: 'test',
        });

        expect(result.uid).toBe('adh59cn');
        expect(result.slug).toBe('new-dashboard-saved');
        expect(result.version).toBe(1);
        expect(result.url).toBe('/d/adh59cn/new-dashboard-saved');
      });
      // TODO: unskip once slug implemented in response
      it.skip('should provide dashboard URL with app sub url configured', async () => {
        const api = new K8sDashboardAPI();

        locationUtil.initialize({
          config: {
            appSubUrl: '/grafana',
          } as GrafanaConfig,
          getTimeRangeForUrl: jest.fn(),
          getVariablesUrlParams: jest.fn(),
        });

        const result = await api.saveDashboard({
          dashboard: {
            title: 'Existing dashboard',
            uid: 'adh59cn',
            schemaVersion: 0,
          },
          message: 'test',
          overwrite: false,
          folderUid: 'test',
        });

        expect(result.slug).toBe('new-dashboard-saved');
        expect(result.uid).toBe('adh59cn');
        expect(result.version).toBe(1);
        expect(result.url).toBe('/grafana/d/adh59cn/new-dashboard-saved');
      });
    });
    describe('saving a new dashboard', () => {
      // TODO: unskip once slug implemented in response
      it.skip('should provide dashboard URL', async () => {
        const api = new K8sDashboardAPI();
        const result = await api.saveDashboard({
          dashboard: {
            title: 'Existing dashboard',
            schemaVersion: 0,
          },
          message: 'test',
          overwrite: false,
          folderUid: 'test',
        });

        expect(result.uid).toBe('adh59cn');
        expect(result.slug).toBe('new-dashboard-saved');
        expect(result.version).toBe(1);
        expect(result.url).toBe('/d/adh59cn/new-dashboard-saved');
      });

      // TODO: unskip once slug implemented in response
      it.skip('should provide dashboard URL with app sub url configured', async () => {
        const api = new K8sDashboardAPI();

        locationUtil.initialize({
          config: {
            appSubUrl: '/grafana',
          } as GrafanaConfig,
          getTimeRangeForUrl: jest.fn(),
          getVariablesUrlParams: jest.fn(),
        });

        const result = await api.saveDashboard({
          dashboard: {
            title: 'Existing dashboard',
            schemaVersion: 0,
          },
          message: 'test',
          overwrite: false,
          folderUid: 'test',
        });

        expect(result.uid).toBe('adh59cn');
        expect(result.slug).toBe('new-dashboard-saved');
        expect(result.version).toBe(1);
        expect(result.url).toBe('/grafana/d/adh59cn/new-dashboard-saved');
      });
    });

    describe('when the metadata the edit started from is known', () => {
      const k8s = { name: 'test-dash', annotations: { [AnnoKeyFolder]: 'folder-a' } };
      const saveCommand = {
        dashboard: { uid: 'test-dash', title: 'Edited', schemaVersion: 42 },
        message: 'test save',
        folderUid: 'folder-a',
        k8s,
        initialMeta: { folderUid: 'folder-a', k8s },
      };

      it('patches the spec and the save annotations of the existing dashboard', async () => {
        const result = await new K8sDashboardAPI().saveDashboard(saveCommand);

        expect(result).toMatchObject({ uid: 'adh59cn', version: 1, status: 'success' });
        expect(mockPatch).toHaveBeenCalledWith(
          '/apis/dashboard.grafana.app/v1beta1/namespaces/default/dashboards/test-dash',
          [
            { op: 'add', path: '/spec', value: { uid: 'test-dash', title: 'Edited', schemaVersion: 42 } },
            { op: 'add', path: '/metadata/annotations/grafana.app~1message', value: 'test save' },
            { op: 'add', path: '/metadata/annotations/grafana.app~1saved-from-ui', value: 'Grafana v11.5.0' },
          ],
          {
            params: { fieldValidation: 'Ignore' },
            headers: { 'Content-Type': 'application/json-patch+json' },
          }
        );
        expect(mockPut).not.toHaveBeenCalled();
      });

      it('writes the whole dashboard when it was deleted since', async () => {
        mockPatch.mockRejectedValueOnce({ status: 404, data: { kind: 'Status', status: 'Failure' } });

        const result = await new K8sDashboardAPI().saveDashboard(saveCommand);

        expect(result).toMatchObject({
          uid: 'adh59cn',
          k8sUid: saveDashboardResponse.metadata.uid,
          status: 'success',
        });
        expect(mockPut.mock.calls[0][1]).toEqual({
          metadata: {
            name: 'test-dash',
            annotations: {
              [AnnoKeyFolder]: 'folder-a',
              [AnnoKeyMessage]: 'test save',
              [AnnoKeyGrantPermissions]: 'default',
              'grafana.app/saved-from-ui': 'Grafana v11.5.0',
            },
          },
          spec: { uid: 'test-dash', title: 'Edited', schemaVersion: 42 },
        });
      });

      it.each([403, 409, 422])('does not overwrite the dashboard when the patch fails with %s', async (status) => {
        const details = { causes: [{ field: 'spec.title', message: 'Required value' }] };
        const error = { status, data: { kind: 'Status', status: 'Failure', details } };
        mockPatch.mockRejectedValueOnce(error);

        await expect(new K8sDashboardAPI().saveDashboard(saveCommand)).rejects.toBe(error);
        expect(mockPut).not.toHaveBeenCalled();
      });
    });

    it('should handle empty string folderUid for root folder', async () => {
      const api = new K8sDashboardAPI();
      const saveCommand = {
        dashboard: {
          uid: 'test-dash',
          title: 'Test Dashboard',
          tags: [],
          timezone: 'browser',
          panels: [],
          time: { from: 'now-6h', to: 'now' },
          timepicker: {},
          templating: { list: [] },
          annotations: { list: [] },
          refresh: '5s',
          schemaVersion: 16,
          version: 0,
          links: [],
        },
        folderUid: '',
        message: 'Move to root folder',
      };

      await api.saveDashboard(saveCommand);

      expect(mockPut).toHaveBeenCalledTimes(1);
      expect(mockPut).toHaveBeenCalledWith(
        '/apis/dashboard.grafana.app/v1beta1/namespaces/default/dashboards/test-dash',
        expect.objectContaining({
          metadata: expect.objectContaining({
            annotations: expect.objectContaining({
              [AnnoKeyFolder]: '',
              [AnnoKeyMessage]: 'Move to root folder',
            }),
          }),
        }),
        { params: { fieldValidation: 'Ignore' } }
      );
    });

    it('should not set folder annotation when folderUid is undefined', async () => {
      const api = new K8sDashboardAPI();
      const saveCommand = {
        dashboard: {
          uid: 'test-dash',
          title: 'Test Dashboard',
          tags: [],
          timezone: 'browser',
          panels: [],
          time: { from: 'now-6h', to: 'now' },
          timepicker: {},
          templating: { list: [] },
          annotations: { list: [] },
          refresh: '5s',
          schemaVersion: 16,
          version: 0,
          links: [],
        },
        message: 'Save without folder',
      };

      await api.saveDashboard(saveCommand);

      expect(mockPut).toHaveBeenCalledTimes(1);
      const callArgs = mockPut.mock.calls[0];
      const requestBody = callArgs[1];
      expect(requestBody.metadata.annotations).not.toHaveProperty(AnnoKeyFolder);
      expect(requestBody.metadata.annotations[AnnoKeyMessage]).toBe('Save without folder');
    });
  });

  describe('draft dashboard create labels', () => {
    const getCreateLabels = jest.fn().mockResolvedValue({ [LabelKeyLifecycle]: LifecycleDraft });

    beforeEach(() => {
      registerDraftDashboardExtension({
        isEnabled: () => true,
        getCreateLabels,
        DraftBadge: () => null,
        SaveAndPublishButton: () => null,
      });
    });

    afterEach(() => {
      registerDraftDashboardExtension(null);
    });

    it('adds the extension labels when creating a dashboard', async () => {
      const api = new K8sDashboardAPI();
      await api.saveDashboard({
        dashboard: { title: 'New dashboard', schemaVersion: 0 },
        k8s: {},
      });

      expect(mockPost).toHaveBeenCalledTimes(1);
      expect(mockPost.mock.calls[0][1].metadata.labels).toEqual({ [LabelKeyLifecycle]: LifecycleDraft });
    });

    it('does not add the extension labels when creating a dashboard published', async () => {
      const api = new K8sDashboardAPI();
      await api.saveDashboard({ dashboard: { title: 'New dashboard', schemaVersion: 0 }, k8s: {}, publish: true });

      expect(mockPost).toHaveBeenCalledTimes(1);
      expect(mockPost.mock.calls[0][1].metadata.labels).toBeUndefined();
      expect(getCreateLabels).not.toHaveBeenCalled();
    });

    it('removes the draft label when saving a draft published', async () => {
      const api = new K8sDashboardAPI();
      await api.saveDashboard({
        dashboard: { title: 'Existing dashboard', uid: 'adh59cn', schemaVersion: 0 },
        k8s: { labels: { [LabelKeyLifecycle]: LifecycleDraft } },
        publish: true,
      });

      expect(mockPut).toHaveBeenCalledTimes(1);
      expect(mockPut.mock.calls[0][1].metadata.labels).toEqual({});
    });

    it('leaves the caller labels untouched when saving published fails', async () => {
      mockPut.mockRejectedValueOnce(new Error('save failed'));
      const labels = { [LabelKeyLifecycle]: LifecycleDraft };
      const api = new K8sDashboardAPI();

      await expect(
        api.saveDashboard({
          dashboard: { title: 'Existing dashboard', uid: 'adh59cn', schemaVersion: 0 },
          k8s: { labels },
          publish: true,
        })
      ).rejects.toThrow('save failed');

      expect(labels).toEqual({ [LabelKeyLifecycle]: LifecycleDraft });
    });

    it('asks the extension for labels even when its cached isEnabled() is false', async () => {
      // Another admin may have turned draft mode on since this page read the setting
      registerDraftDashboardExtension({
        isEnabled: () => false,
        getCreateLabels,
        DraftBadge: () => null,
        SaveAndPublishButton: () => null,
      });
      const api = new K8sDashboardAPI();
      await api.saveDashboard({ dashboard: { title: 'New dashboard', schemaVersion: 0 }, k8s: {} });

      expect(getCreateLabels).toHaveBeenCalledTimes(1);
      expect(mockPost.mock.calls[0][1].metadata.labels).toEqual({ [LabelKeyLifecycle]: LifecycleDraft });
    });

    it('does not add labels when the extension returns none', async () => {
      registerDraftDashboardExtension({
        isEnabled: () => false,
        getCreateLabels,
        DraftBadge: () => null,
        SaveAndPublishButton: () => null,
      });
      getCreateLabels.mockResolvedValueOnce({});
      const api = new K8sDashboardAPI();
      await api.saveDashboard({ dashboard: { title: 'New dashboard', schemaVersion: 0 }, k8s: {} });

      expect(getCreateLabels).toHaveBeenCalledTimes(1);
      expect(mockPost).toHaveBeenCalledTimes(1);
      expect(mockPost.mock.calls[0][1].metadata.labels).toBeUndefined();
    });

    describe('draft lifecycle events', () => {
      let draftCreated: jest.SpyInstance;
      let createdWithoutDraftLabel: jest.SpyInstance;

      beforeEach(() => {
        draftCreated = jest.spyOn(DashboardInteractions, 'draftCreated').mockImplementation(() => {});
        createdWithoutDraftLabel = jest
          .spyOn(DashboardInteractions, 'createdWithoutDraftLabel')
          .mockImplementation(() => {});
        // The create response carries the labels the request was stored with
        mockPost.mockImplementation((_url, body) => ({
          ...saveDashboardResponse,
          metadata: { ...saveDashboardResponse.metadata, labels: body.metadata.labels },
        }));
      });

      afterEach(() => {
        draftCreated.mockRestore();
        createdWithoutDraftLabel.mockRestore();
        mockPost.mockResolvedValue(saveDashboardResponse);
      });

      it('reports draft_created once after creating a dashboard with the draft label', async () => {
        const api = new K8sDashboardAPI();
        await api.saveDashboard({
          dashboard: { title: 'New dashboard', schemaVersion: 0 },
          k8s: {},
          createdFrom: 'import',
        });

        expect(draftCreated).toHaveBeenCalledTimes(1);
        expect(draftCreated).toHaveBeenCalledWith({ dashboardUid: 'adh59cn', createdFrom: 'import' });
        expect(createdWithoutDraftLabel).not.toHaveBeenCalled();
      });

      it('does not report draft_created when the create fails', async () => {
        mockPost.mockRejectedValueOnce(new Error('save failed'));
        const api = new K8sDashboardAPI();

        await expect(
          api.saveDashboard({ dashboard: { title: 'New dashboard', schemaVersion: 0 }, k8s: {} })
        ).rejects.toThrow('save failed');

        expect(draftCreated).not.toHaveBeenCalled();
        expect(createdWithoutDraftLabel).not.toHaveBeenCalled();
      });

      it('reports label_missing when the draft label was requested but not stored', async () => {
        mockPost.mockResolvedValueOnce(saveDashboardResponse);
        const api = new K8sDashboardAPI();
        await api.saveDashboard({ dashboard: { title: 'New dashboard', schemaVersion: 0 }, k8s: {} });

        expect(draftCreated).not.toHaveBeenCalled();
        expect(createdWithoutDraftLabel).toHaveBeenCalledTimes(1);
        expect(createdWithoutDraftLabel).toHaveBeenCalledWith({
          dashboardUid: 'adh59cn',
          createdFrom: 'unknown',
          reason: 'label_missing',
        });
      });

      it('does not report label_missing when a fresh read says draft mode is off', async () => {
        // The cached isEnabled() still says on, but getCreateLabels() read draft mode fresh and returned no label
        getCreateLabels.mockResolvedValueOnce({});
        const api = new K8sDashboardAPI();
        await api.saveDashboard({ dashboard: { title: 'New dashboard', schemaVersion: 0 }, k8s: {} });

        expect(draftCreated).not.toHaveBeenCalled();
        expect(createdWithoutDraftLabel).not.toHaveBeenCalled();
      });

      it('resolves the save when reporting the create throws', async () => {
        draftCreated.mockImplementation(() => {
          throw new Error('tracking failed');
        });
        const api = new K8sDashboardAPI();

        await expect(
          api.saveDashboard({ dashboard: { title: 'New dashboard', schemaVersion: 0 }, k8s: {} })
        ).resolves.toMatchObject({
          uid: 'adh59cn',
          status: 'success',
        });
        expect(draftCreated).toHaveBeenCalledTimes(1);
      });

      it('reports a create saved published while draft mode is on', async () => {
        const api = new K8sDashboardAPI();
        await api.saveDashboard({
          dashboard: { title: 'New dashboard', schemaVersion: 0 },
          k8s: {},
          publish: true,
          createdFrom: 'new_dashboard',
        });

        expect(draftCreated).not.toHaveBeenCalled();
        expect(createdWithoutDraftLabel).toHaveBeenCalledWith({
          dashboardUid: 'adh59cn',
          createdFrom: 'new_dashboard',
          reason: 'published',
        });
      });

      it('does not report draft events when updating a dashboard', async () => {
        // The update response carries the labels the request was stored with
        mockPut.mockImplementationOnce((_url, body) => ({
          ...saveDashboardResponse,
          metadata: { ...saveDashboardResponse.metadata, labels: body.metadata.labels },
        }));
        const api = new K8sDashboardAPI();
        await api.saveDashboard({
          dashboard: { title: 'Existing dashboard', uid: 'adh59cn', schemaVersion: 0 },
          k8s: { labels: { [LabelKeyLifecycle]: LifecycleDraft } },
        });

        expect(draftCreated).not.toHaveBeenCalled();
        expect(createdWithoutDraftLabel).not.toHaveBeenCalled();
      });
    });

    it('does not ask for or add the extension labels when updating a dashboard', async () => {
      const api = new K8sDashboardAPI();
      await api.saveDashboard({
        dashboard: { title: 'Existing dashboard', uid: 'adh59cn', schemaVersion: 0 },
        k8s: {},
      });

      expect(mockPut).toHaveBeenCalledTimes(1);
      expect(mockPut.mock.calls[0][1].metadata.labels).toBeUndefined();
      expect(getCreateLabels).not.toHaveBeenCalled();
    });
  });

  describe('version error handling', () => {
    it('should throw DashboardVersionError for v2beta1 conversion error', async () => {
      const mockDashboardWithError = {
        ...mockDashboardDto,
        status: {
          conversion: {
            failed: true,
            error: 'backend conversion not yet implemented',
            storedVersion: 'v2beta1',
          },
        },
      };

      mockGet.mockResolvedValueOnce(mockDashboardWithError);

      const api = new K8sDashboardAPI();
      await expect(api.getDashboardDTO('test')).rejects.toThrow('backend conversion not yet implemented');
    });

    it.each(['v0alpha1', 'v1beta1'])('should not throw for %s conversion errors', async (correctStoredVersion) => {
      const mockDashboardWithError = {
        ...mockDashboardDto,
        status: {
          conversion: {
            failed: true,
            error: 'other-error',
            storedVersion: correctStoredVersion,
          },
        },
      };

      jest.spyOn(backendSrv, 'get').mockResolvedValueOnce(mockDashboardWithError);

      const api = new K8sDashboardAPI();
      await expect(api.getDashboardDTO('test')).resolves.toBeDefined();
    });
  });

  describe('listDashboardHistory', () => {
    it('should return all versions in a single request when no pagination needed', async () => {
      const mockHistory = {
        metadata: { resourceVersion: '1' },
        items: [
          { ...mockDashboardDto, metadata: { ...mockDashboardDto.metadata, generation: 3 } },
          { ...mockDashboardDto, metadata: { ...mockDashboardDto.metadata, generation: 2 } },
          { ...mockDashboardDto, metadata: { ...mockDashboardDto.metadata, generation: 1 } },
        ],
      };
      mockGet.mockResolvedValueOnce(mockHistory);

      const api = new K8sDashboardAPI();
      const result = await api.listDashboardHistory('dash-uid');

      expect(result.items).toHaveLength(3);
      expect(mockGet).toHaveBeenCalledTimes(1);
    });

    it('should follow pagination tokens across multiple pages', async () => {
      const page1 = {
        metadata: { resourceVersion: '1', continue: 'token-page2' },
        items: [
          { ...mockDashboardDto, metadata: { ...mockDashboardDto.metadata, generation: 5 } },
          { ...mockDashboardDto, metadata: { ...mockDashboardDto.metadata, generation: 4 } },
        ],
      };
      const page2 = {
        metadata: { resourceVersion: '1', continue: 'token-page3' },
        items: [
          { ...mockDashboardDto, metadata: { ...mockDashboardDto.metadata, generation: 3 } },
          { ...mockDashboardDto, metadata: { ...mockDashboardDto.metadata, generation: 2 } },
        ],
      };
      const page3 = {
        metadata: { resourceVersion: '1' },
        items: [{ ...mockDashboardDto, metadata: { ...mockDashboardDto.metadata, generation: 1 } }],
      };

      mockGet.mockResolvedValueOnce(page1).mockResolvedValueOnce(page2).mockResolvedValueOnce(page3);

      const api = new K8sDashboardAPI();
      const result = await api.listDashboardHistory('dash-uid');

      expect(result.items).toHaveLength(5);
      expect(mockGet).toHaveBeenCalledTimes(3);
      // Verify continue token is not set on the final result
      expect(result.metadata.continue).toBeUndefined();
    });
  });

  describe('getDeletedDashboard', () => {
    it('should query the recently-deleted listing by name and return the matching item', async () => {
      const deletedItem = { ...mockDashboardDto, metadata: { ...mockDashboardDto.metadata, name: 'deleted-dash-1' } };
      mockGet.mockResolvedValueOnce({ metadata: { resourceVersion: '1' }, items: [deletedItem] });

      const api = new K8sDashboardAPI();
      const result = await api.getDeletedDashboard('deleted-dash-1');

      expect(mockGet).toHaveBeenCalledWith(expect.stringContaining('/dashboards'), {
        labelSelector: 'grafana.app/get-trash=true',
        fieldSelector: 'metadata.name=deleted-dash-1',
      });
      expect(result).toBe(deletedItem);
    });

    it('should return undefined when the recently-deleted listing is empty', async () => {
      mockGet.mockResolvedValueOnce({ metadata: { resourceVersion: '1' }, items: [] });

      const api = new K8sDashboardAPI();
      const result = await api.getDeletedDashboard('deleted-dash-1');

      expect(result).toBeUndefined();
    });
  });

  describe('getDashboardHistoryVersions', () => {
    it('should stop requesting history once the requested versions are found', async () => {
      mockGet.mockResolvedValueOnce({
        metadata: { resourceVersion: '1', continue: 'token-page2' },
        items: [
          { ...mockDashboardDto, metadata: { ...mockDashboardDto.metadata, generation: 3 } },
          { ...mockDashboardDto, metadata: { ...mockDashboardDto.metadata, generation: 2 } },
        ],
      });

      const api = new K8sDashboardAPI();
      const result = await api.getDashboardHistoryVersions('dash-uid', [3]);

      expect(result.map((item) => item.metadata.generation)).toEqual([3]);
      expect(mockGet).toHaveBeenCalledTimes(1);
    });

    it('should follow the continue token while versions are still missing', async () => {
      mockGet
        .mockResolvedValueOnce({
          metadata: { resourceVersion: '1', continue: 'token-page2' },
          items: [{ ...mockDashboardDto, metadata: { ...mockDashboardDto.metadata, generation: 3 } }],
        })
        .mockResolvedValueOnce({
          metadata: { resourceVersion: '1' },
          items: [{ ...mockDashboardDto, metadata: { ...mockDashboardDto.metadata, generation: 1 } }],
        });

      const api = new K8sDashboardAPI();
      const result = await api.getDashboardHistoryVersions('dash-uid', [1]);

      expect(result.map((item) => item.metadata.generation)).toEqual([1]);
      expect(mockGet).toHaveBeenCalledTimes(2);
      expect(mockGet).toHaveBeenLastCalledWith(
        expect.any(String),
        expect.objectContaining({ limit: 1000, continue: 'token-page2' })
      );
    });
  });

  describe('restoreDashboardVersion', () => {
    it('restores the spec and leaves the current metadata as it is', async () => {
      // History list: version 3 was in 'old-folder'
      mockGet.mockResolvedValueOnce({
        metadata: { resourceVersion: '1' },
        items: [
          {
            ...mockDashboardDto,
            metadata: {
              ...mockDashboardDto.metadata,
              generation: 3,
              annotations: { [AnnoKeyFolder]: 'old-folder' },
            },
            spec: { title: 'Version 3', schemaVersion: 42 },
          },
        ],
      });

      // Current dashboard is in 'current-folder'
      mockGet.mockResolvedValueOnce({
        ...mockDashboardDto,
        metadata: {
          ...mockDashboardDto.metadata,
          annotations: { [AnnoKeyFolder]: 'current-folder' },
        },
      });

      const api = new K8sDashboardAPI();
      await api.restoreDashboardVersion('dash-uid', 3);

      expect(mockPatch.mock.calls[0][1]).toEqual([
        { op: 'add', path: '/spec', value: { uid: 'dash-uid', title: 'Version 3', schemaVersion: 42 } },
        {
          op: 'add',
          path: '/metadata/annotations/grafana.app~1message',
          value: 'Restored from version 3',
        },
        { op: 'add', path: '/metadata/annotations/grafana.app~1saved-from-ui', value: 'Grafana v11.5.0' },
      ]);
    });
  });

  describe('restoreDashboard', () => {
    it('should send only metadata and spec, without apiVersion, kind, or status', async () => {
      const dashboardToRestore = {
        ...mockDashboardDto,
        metadata: {
          ...mockDashboardDto.metadata,
          resourceVersion: '123456',
        },
        status: { conversion: { failed: false, storedVersion: 'v0alpha1' } },
      };

      const api = new K8sDashboardAPI();
      const result = await api.restoreDashboard(dashboardToRestore);

      const payload = mockPost.mock.calls[0][1];
      expect(payload).not.toHaveProperty('apiVersion');
      expect(payload).not.toHaveProperty('kind');
      expect(payload).not.toHaveProperty('status');
      expect(payload.metadata.resourceVersion).toBe('');
      expect(payload).toHaveProperty('spec');
      expect(result).toEqual(saveDashboardResponse);
    });

    it('should preserve dashboard folder metadata', async () => {
      const dashboardToRestore = {
        ...mockDashboardDto,
        metadata: {
          ...mockDashboardDto.metadata,
          annotations: {
            ...(mockDashboardDto.metadata.annotations || {}),
            [AnnoKeyFolder]: 'randomFolderUid',
          },
        },
      };

      const api = new K8sDashboardAPI();
      await api.restoreDashboard(dashboardToRestore);

      const payload = mockPost.mock.calls[0][1];
      expect(payload.metadata.annotations).toEqual(
        expect.objectContaining({
          [AnnoKeyFolder]: 'randomFolderUid',
          [AnnoKeyGrantPermissions]: 'default',
        })
      );
    });
  });
});
