import {
  type Spec as DashboardV2Spec,
  defaultSpec as defaultDashboardV2Spec,
} from '@grafana/schema/apis/dashboard.grafana.app/v2';
import { getCombinedFolder } from 'app/api/clients/folder/v1beta1/hooks';
import {
  AnnoKeyFolder,
  AnnoKeyFolderTitle,
  AnnoKeyFolderUrl,
  AnnoKeyGrantPermissions,
  AnnoKeyMessage,
  AnnoKeySavedFromUI,
  DeprecatedInternalId,
  LabelKeyLifecycle,
  LifecycleDraft,
} from 'app/features/apiserver/types';
import { registerDraftDashboardExtension } from 'app/features/dashboard-scene/saving/enterprise-components/DraftDashboardExtension';
import { DashboardInteractions } from 'app/features/dashboard-scene/utils/interactions';

import { dashboardAPIVersionResolver } from './DashboardAPIVersionResolver';
import { type DashboardWithAccessInfo, type DashboardWithLoadInfo } from './types';
import { K8sDashboardV2API } from './v2';
jest.mock('app/api/clients/folder/v1beta1/hooks', () =>
  jest
    .requireActual('test/helpers/partialMock')
    .partialMock(jest.requireActual('app/api/clients/folder/v1beta1/hooks'), {
      getCombinedFolder: jest.fn((...args) =>
        jest.requireActual('app/api/clients/folder/v1beta1/hooks').getCombinedFolder(...args)
      ),
    })
);

const mockDashboardDto: DashboardWithAccessInfo<DashboardV2Spec> = {
  kind: 'DashboardWithAccessInfo',
  apiVersion: 'v0alpha1',

  metadata: {
    name: 'dash-uid',
    generation: 1,
    resourceVersion: '1',
    creationTimestamp: '1',
    annotations: {},
  },
  spec: {
    ...defaultDashboardV2Spec(),
  },
  access: {},
};

// Create mock get, put, and post functions that we can spy on
const mockGet = jest.fn().mockResolvedValue(mockDashboardDto);

const mockPut = jest.fn().mockImplementation((url, data) => {
  return {
    apiVersion: 'dashboard.grafana.app/v2',
    kind: 'Dashboard',
    metadata: {
      name: data.metadata?.name,
      generation: 2,
      resourceVersion: '2',
      creationTimestamp: new Date().toISOString(),
      labels: data.metadata?.labels,
      annotations: data.metadata?.annotations,
    },
    spec: data.spec,
  };
});

const mockPatch = jest.fn();

const mockPost = jest.fn().mockImplementation((url, data) => {
  return {
    apiVersion: 'dashboard.grafana.app/v2',
    kind: 'Dashboard',
    metadata: {
      name: data.metadata?.name || 'restored-dash',
      generation: 1,
      resourceVersion: '1',
      creationTimestamp: new Date().toISOString(),
      labels: data.metadata?.labels,
      annotations: data.metadata?.annotations,
    },
    spec: data.spec,
  };
});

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
      ...jest.requireActual('@grafana/runtime').config.buildInfo,
      versionString: '10.0.0',
    },
  },
}));

jest.mock('app/features/live/dashboard/dashboardWatcher', () => ({
  ignoreNextSave: jest.fn(),
}));

describe('v2 dashboard API', () => {
  beforeEach(() => {
    jest.clearAllMocks();
    dashboardAPIVersionResolver.set({ v1: 'v1', v2: 'v2' });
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

    const api = new K8sDashboardV2API();
    // because the API can currently return both DashboardDTO and DashboardWithAccessInfo<DashboardV2Spec> based on the
    // parameter convertToV1, we need to cast the result to DashboardWithAccessInfo<DashboardV2Spec> to be able to
    // access
    const result = (await api.getDashboardDTO('test')) as DashboardWithAccessInfo<DashboardV2Spec>;
    expect(result.metadata.annotations![AnnoKeyFolderTitle]).toBe('New Folder');
    expect(result.metadata.annotations![AnnoKeyFolderUrl]).toBe('/folder/url');
    expect(result.metadata.annotations![AnnoKeyFolder]).toBe('new-folder');
  });

  // The apiserver resolves library panel repeats while converting for v2 spec so libraryPanelRepeatUnresolved is unset.
  it('leaves the response unmarked, so LibraryPanelBehavior treats its repeats as resolved', async () => {
    mockGet.mockResolvedValueOnce(mockDashboardDto);

    const api = new K8sDashboardV2API();
    const result = (await api.getDashboardDTO('test')) as DashboardWithLoadInfo<DashboardV2Spec>;

    expect(result.libraryPanelRepeatUnresolved).toBe(undefined);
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

    const api = new K8sDashboardV2API();
    await expect(api.getDashboardDTO('test')).rejects.toThrow('Failed to load folder');
  });

  it('should not throw an error if folder is not found and user has access to dashboard but not to folder', async () => {
    mockGet.mockResolvedValueOnce({
      ...mockDashboardDto,
      metadata: { ...mockDashboardDto.metadata, annotations: { [AnnoKeyFolder]: 'new-folder' } },
    });
    jest.mocked(getCombinedFolder).mockRejectedValueOnce({ message: 'folder not found', status: 403 });

    const api = new K8sDashboardV2API();
    const dashboardDTO = await api.getDashboardDTO('test');
    expect(dashboardDTO.spec).toMatchObject({
      title: '',
    });
  });
  describe('v2 dashboard API - Save', () => {
    beforeEach(() => {
      jest.clearAllMocks();
    });

    const defaultSaveCommand = {
      dashboard: defaultDashboardV2Spec(),
      message: 'test save',
      folderUid: 'test-folder',
      k8s: {
        name: 'test-dash',
        labels: {
          [DeprecatedInternalId]: '123',
        },

        annotations: {
          [AnnoKeyFolder]: 'new-folder',
          [AnnoKeyMessage]: 'test save',
        },
      },
    };

    // TODO: unskip once slug implemented in response
    it.skip('should create new dashboard', async () => {
      const api = new K8sDashboardV2API();
      const result = await api.saveDashboard({
        ...defaultSaveCommand,
        dashboard: {
          ...defaultSaveCommand.dashboard,
          title: 'test-dashboard',
        },
      });

      expect(result).toEqual({
        id: 123,
        uid: 'test-dash',
        url: '/d/test-dash/testdashboard',
        slug: 'testdashboard',
        status: 'success',
        version: 2,
      });
    });

    // TODO: unskip once slug implemented in response
    it.skip('should update existing dashboard', async () => {
      const api = new K8sDashboardV2API();

      const result = await api.saveDashboard({
        ...defaultSaveCommand,
        dashboard: {
          ...defaultSaveCommand.dashboard,
          title: 'chaing-title-dashboard',
        },
        k8s: {
          ...defaultSaveCommand.k8s,
          name: 'existing-dash',
        },
      });
      expect(result.slug).toBe('chaingtitledashboard');
      expect(result.version).toBe(2);
    });

    it('should update existing dashboard that is store in a folder', async () => {
      const api = new K8sDashboardV2API();
      await api.saveDashboard({
        dashboard: {
          ...defaultSaveCommand.dashboard,
          title: 'chaing-title-dashboard',
        },
        folderUid: 'folderUidXyz',
        k8s: {
          name: 'existing-dash',
          annotations: {
            [AnnoKeyFolder]: 'folderUidXyz',
            [AnnoKeyFolderUrl]: 'url folder used in the client',
            [AnnoKeyFolderTitle]: 'title folder used in the client',
          },
        },
      });
      expect(mockPut).toHaveBeenCalledTimes(1);
      expect(mockPut).toHaveBeenCalledWith(
        '/apis/dashboard.grafana.app/v2/namespaces/default/dashboards/existing-dash',
        {
          metadata: {
            name: 'existing-dash',
            annotations: {
              [AnnoKeyFolder]: 'folderUidXyz',
              [AnnoKeyGrantPermissions]: 'default',
              [AnnoKeySavedFromUI]: '10.0.0',
            },
          },
          spec: {
            ...defaultSaveCommand.dashboard,
            title: 'chaing-title-dashboard',
          },
        },
        { params: undefined }
      );
    });

    describe('when the metadata the edit started from is known', () => {
      const k8s = { name: 'existing-dash', annotations: { [AnnoKeyFolder]: 'folder-a' } };
      const saveCommand = {
        dashboard: { ...defaultDashboardV2Spec(), title: 'Edited' },
        message: 'test save',
        folderUid: 'folder-a',
        showErrorAlert: false,
        k8s,
        initialMeta: { folderUid: 'folder-a', k8s },
      };

      it('patches the spec and the save annotations of the existing dashboard', async () => {
        mockPatch.mockResolvedValueOnce({ ...mockDashboardDto, metadata: { name: 'existing-dash', generation: 7 } });

        const result = await new K8sDashboardV2API().saveDashboard(saveCommand);

        expect(result).toMatchObject({ uid: 'existing-dash', version: 7, status: 'success' });
        expect(mockPatch).toHaveBeenCalledWith(
          '/apis/dashboard.grafana.app/v2/namespaces/default/dashboards/existing-dash',
          [
            { op: 'add', path: '/spec', value: { ...defaultDashboardV2Spec(), title: 'Edited' } },
            { op: 'add', path: '/metadata/annotations/grafana.app~1message', value: 'test save' },
            { op: 'add', path: '/metadata/annotations/grafana.app~1saved-from-ui', value: '10.0.0' },
          ],
          {
            params: undefined,
            headers: { 'Content-Type': 'application/json-patch+json' },
            showErrorAlert: false,
          }
        );
        expect(mockPut).not.toHaveBeenCalled();
      });

      it('writes the whole dashboard when it was deleted since', async () => {
        mockPatch.mockRejectedValueOnce({ status: 404, data: { kind: 'Status', status: 'Failure' } });
        mockPut.mockResolvedValueOnce({ ...mockDashboardDto, metadata: { name: 'existing-dash', uid: 'created-uid' } });

        const result = await new K8sDashboardV2API().saveDashboard(saveCommand);

        expect(result).toMatchObject({ uid: 'existing-dash', k8sUid: 'created-uid', status: 'success' });
        expect(mockPut.mock.calls[0][1]).toEqual({
          metadata: {
            name: 'existing-dash',
            annotations: {
              [AnnoKeyFolder]: 'folder-a',
              [AnnoKeyMessage]: 'test save',
              [AnnoKeyGrantPermissions]: 'default',
              [AnnoKeySavedFromUI]: '10.0.0',
            },
          },
          spec: { ...defaultDashboardV2Spec(), title: 'Edited' },
        });
      });

      it.each([403, 409, 422])('does not overwrite the dashboard when the patch fails with %s', async (status) => {
        const details = { causes: [{ field: 'spec.title', message: 'Required value' }] };
        const error = { status, data: { kind: 'Status', status: 'Failure', details } };
        mockPatch.mockRejectedValueOnce(error);

        await expect(new K8sDashboardV2API().saveDashboard(saveCommand)).rejects.toBe(error);
        expect(mockPut).not.toHaveBeenCalled();
      });
    });

    it('should create a dashboard under the name given when the command asks to create it', async () => {
      const api = new K8sDashboardV2API();

      await api.saveDashboard({ dashboard: defaultDashboardV2Spec(), k8s: { name: 'reserved-uid' }, create: true });

      expect(mockPut).not.toHaveBeenCalled();
      expect(mockPost).toHaveBeenCalledTimes(1);
      expect(mockPost.mock.calls[0][1].metadata.name).toBe('reserved-uid');
    });

    it('should suppress the global error toast when the caller sets showErrorAlert false', async () => {
      const api = new K8sDashboardV2API();

      await api.saveDashboard({ ...defaultSaveCommand, showErrorAlert: false });

      expect(mockPut.mock.calls[0][2]).toEqual({ params: undefined, showErrorAlert: false });
    });

    it('should suppress the global error toast on create when the caller sets showErrorAlert false', async () => {
      const api = new K8sDashboardV2API();

      await api.saveDashboard({ ...defaultSaveCommand, k8s: undefined, showErrorAlert: false });

      expect(mockPost.mock.calls[0][2]).toEqual({ params: undefined, showErrorAlert: false });
    });

    it('should handle empty string folderUid for root folder', async () => {
      const api = new K8sDashboardV2API();
      const saveCommand = {
        dashboard: defaultDashboardV2Spec(),
        folderUid: '',
        message: 'Move to root folder',
        k8s: {
          name: 'existing-dash',
          annotations: {
            [AnnoKeyFolder]: 'some-previous-folder',
            [AnnoKeyFolderUrl]: 'some-folder-url',
            [AnnoKeyFolderTitle]: 'Some Folder Title',
          },
        },
      };

      await api.saveDashboard(saveCommand);

      expect(mockPut).toHaveBeenCalledTimes(1);
      expect(mockPut).toHaveBeenCalledWith(
        '/apis/dashboard.grafana.app/v2/namespaces/default/dashboards/existing-dash',
        {
          metadata: {
            name: 'existing-dash',
            annotations: {
              [AnnoKeyFolder]: '',
              [AnnoKeyGrantPermissions]: 'default',
              [AnnoKeyMessage]: 'Move to root folder',
              [AnnoKeySavedFromUI]: '10.0.0',
            },
          },
          spec: defaultDashboardV2Spec(),
        },
        { params: undefined }
      );

      const callArgs = mockPut.mock.calls[0];
      const requestBody = callArgs[1];
      expect(requestBody.metadata.annotations).not.toHaveProperty(AnnoKeyFolderUrl);
      expect(requestBody.metadata.annotations).not.toHaveProperty(AnnoKeyFolderTitle);
    });

    it('should not set folder annotation when folderUid is undefined', async () => {
      const api = new K8sDashboardV2API();
      const saveCommand = {
        dashboard: defaultDashboardV2Spec(),
        message: 'Save without folder',
        k8s: {
          name: 'existing-dash',
        },
      };

      await api.saveDashboard(saveCommand);
      expect(mockPut).toHaveBeenCalledTimes(1);

      const callArgs = mockPut.mock.calls[0];
      const requestBody = callArgs[1];
      expect(requestBody.metadata.annotations).not.toHaveProperty(AnnoKeyFolder);
      expect(requestBody.metadata.annotations[AnnoKeyMessage]).toBe('Save without folder');
    });

    it('does not send resourceVersion when creating a dashboard', async () => {
      const api = new K8sDashboardV2API();
      await api.saveDashboard({
        dashboard: defaultDashboardV2Spec(),
        k8s: { resourceVersion: '0' },
      });

      expect(mockPut).not.toHaveBeenCalled();
      expect(mockPost).toHaveBeenCalledTimes(1);
      expect(mockPost.mock.calls[0][1].metadata).not.toHaveProperty('resourceVersion');
    });

    it.each([
      ['update path (metadata.name set)', { name: 'imported-dash' }, mockPut],
      ['create path (metadata.name unset)', {}, mockPost],
    ])('should set grant-permissions annotation on the %s', async (_name, k8s, requestMock) => {
      const api = new K8sDashboardV2API();
      await api.saveDashboard({ dashboard: defaultDashboardV2Spec(), k8s });

      expect(requestMock).toHaveBeenCalledTimes(1);
      const requestBody = requestMock.mock.calls[0][1];
      expect(requestBody.metadata.annotations).toEqual(
        expect.objectContaining({ [AnnoKeyGrantPermissions]: 'default' })
      );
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
      const api = new K8sDashboardV2API();
      await api.saveDashboard({ dashboard: defaultDashboardV2Spec(), k8s: {} });

      expect(mockPost).toHaveBeenCalledTimes(1);
      expect(mockPost.mock.calls[0][1].metadata.labels).toEqual({ [LabelKeyLifecycle]: LifecycleDraft });
    });

    it('does not add the extension labels when creating a dashboard published', async () => {
      const api = new K8sDashboardV2API();
      await api.saveDashboard({ dashboard: defaultDashboardV2Spec(), k8s: {}, publish: true });

      expect(mockPost).toHaveBeenCalledTimes(1);
      expect(mockPost.mock.calls[0][1].metadata.labels).toBeUndefined();
      expect(getCreateLabels).not.toHaveBeenCalled();
    });

    it('removes the draft label when saving a draft published', async () => {
      const api = new K8sDashboardV2API();
      await api.saveDashboard({
        dashboard: defaultDashboardV2Spec(),
        k8s: { name: 'test-dash', labels: { [LabelKeyLifecycle]: LifecycleDraft } },
        publish: true,
      });

      expect(mockPut).toHaveBeenCalledTimes(1);
      expect(mockPut.mock.calls[0][1].metadata.labels).toEqual({});
    });

    it('asks the extension for labels even when its cached isEnabled() is false', async () => {
      // Another admin may have turned draft mode on since this page read the setting
      registerDraftDashboardExtension({
        isEnabled: () => false,
        getCreateLabels,
        DraftBadge: () => null,
        SaveAndPublishButton: () => null,
      });
      const api = new K8sDashboardV2API();
      await api.saveDashboard({ dashboard: defaultDashboardV2Spec(), k8s: {} });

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
      const api = new K8sDashboardV2API();
      await api.saveDashboard({ dashboard: defaultDashboardV2Spec(), k8s: {} });

      expect(getCreateLabels).toHaveBeenCalledTimes(1);
      expect(mockPost).toHaveBeenCalledTimes(1);
      expect(mockPost.mock.calls[0][1].metadata.labels).toBeUndefined();
    });

    it('leaves the caller labels untouched when saving published fails', async () => {
      mockPut.mockRejectedValueOnce(new Error('save failed'));
      const labels = { [LabelKeyLifecycle]: LifecycleDraft };
      const api = new K8sDashboardV2API();

      await expect(
        api.saveDashboard({ dashboard: defaultDashboardV2Spec(), k8s: { name: 'test-dash', labels }, publish: true })
      ).rejects.toThrow('save failed');

      expect(labels).toEqual({ [LabelKeyLifecycle]: LifecycleDraft });
    });

    describe('draft lifecycle events', () => {
      let draftCreated: jest.SpyInstance;
      let createdWithoutDraftLabel: jest.SpyInstance;

      beforeEach(() => {
        draftCreated = jest.spyOn(DashboardInteractions, 'draftCreated').mockImplementation(() => {});
        createdWithoutDraftLabel = jest
          .spyOn(DashboardInteractions, 'createdWithoutDraftLabel')
          .mockImplementation(() => {});
      });

      afterEach(() => {
        draftCreated.mockRestore();
        createdWithoutDraftLabel.mockRestore();
      });

      it('reports draft_created once after creating a dashboard with the draft label', async () => {
        const api = new K8sDashboardV2API();
        await api.saveDashboard({ dashboard: defaultDashboardV2Spec(), k8s: {}, createdFrom: 'import' });

        expect(draftCreated).toHaveBeenCalledTimes(1);
        expect(draftCreated).toHaveBeenCalledWith({ dashboardUid: 'restored-dash', createdFrom: 'import' });
        expect(createdWithoutDraftLabel).not.toHaveBeenCalled();
      });

      it('does not report draft_created when the create fails', async () => {
        mockPost.mockRejectedValueOnce(new Error('save failed'));
        const api = new K8sDashboardV2API();

        await expect(api.saveDashboard({ dashboard: defaultDashboardV2Spec(), k8s: {} })).rejects.toThrow(
          'save failed'
        );

        expect(draftCreated).not.toHaveBeenCalled();
        expect(createdWithoutDraftLabel).not.toHaveBeenCalled();
      });

      it('reports label_missing when the draft label was requested but not stored', async () => {
        mockPost.mockImplementationOnce((_url, data) => ({
          metadata: { name: data.metadata?.name || 'restored-dash' },
          spec: data.spec,
        }));
        const api = new K8sDashboardV2API();
        await api.saveDashboard({ dashboard: defaultDashboardV2Spec(), k8s: {} });

        expect(draftCreated).not.toHaveBeenCalled();
        expect(createdWithoutDraftLabel).toHaveBeenCalledTimes(1);
        expect(createdWithoutDraftLabel).toHaveBeenCalledWith({
          dashboardUid: 'restored-dash',
          createdFrom: 'unknown',
          reason: 'label_missing',
        });
      });

      it('does not report label_missing when a fresh read says draft mode is off', async () => {
        // The cached isEnabled() still says on, but getCreateLabels() read draft mode fresh and returned no label
        getCreateLabels.mockResolvedValueOnce({});
        const api = new K8sDashboardV2API();
        await api.saveDashboard({ dashboard: defaultDashboardV2Spec(), k8s: {} });

        expect(draftCreated).not.toHaveBeenCalled();
        expect(createdWithoutDraftLabel).not.toHaveBeenCalled();
      });

      it('resolves the save when reporting the create throws', async () => {
        draftCreated.mockImplementation(() => {
          throw new Error('tracking failed');
        });
        const api = new K8sDashboardV2API();

        await expect(api.saveDashboard({ dashboard: defaultDashboardV2Spec(), k8s: {} })).resolves.toMatchObject({
          uid: 'restored-dash',
          status: 'success',
        });
        expect(draftCreated).toHaveBeenCalledTimes(1);
      });

      it('reports a create saved published while draft mode is on', async () => {
        const api = new K8sDashboardV2API();
        await api.saveDashboard({
          dashboard: defaultDashboardV2Spec(),
          k8s: {},
          publish: true,
          createdFrom: 'new_dashboard',
        });

        expect(draftCreated).not.toHaveBeenCalled();
        expect(createdWithoutDraftLabel).toHaveBeenCalledWith({
          dashboardUid: 'restored-dash',
          createdFrom: 'new_dashboard',
          reason: 'published',
        });
      });

      it('does not report draft events when updating a dashboard', async () => {
        const api = new K8sDashboardV2API();
        await api.saveDashboard({
          dashboard: defaultDashboardV2Spec(),
          k8s: { name: 'test-dash', labels: { [LabelKeyLifecycle]: LifecycleDraft } },
        });

        expect(draftCreated).not.toHaveBeenCalled();
        expect(createdWithoutDraftLabel).not.toHaveBeenCalled();
      });
    });

    it('does not ask for or add the extension labels when updating a dashboard', async () => {
      const api = new K8sDashboardV2API();
      await api.saveDashboard({
        dashboard: defaultDashboardV2Spec(),
        k8s: { name: 'test-dash' },
      });

      expect(mockPut).toHaveBeenCalledTimes(1);
      expect(mockPut.mock.calls[0][1].metadata.labels).toBeUndefined();
      expect(getCreateLabels).not.toHaveBeenCalled();
    });
  });

  describe('version error handling', () => {
    it('should throw DashboardVersionError for v0alpha1 conversion error and v2 spec', async () => {
      const mockDashboardWithError = {
        ...mockDashboardDto,
        status: {
          conversion: {
            failed: true,
            error: 'backend conversion not yet implemented',
            storedVersion: 'v0alpha1',
          },
        },
      };

      mockGet.mockResolvedValueOnce(mockDashboardWithError);

      const api = new K8sDashboardV2API();
      await expect(api.getDashboardDTO('test')).rejects.toThrow('backend conversion not yet implemented');
    });

    it('should throw DashboardVersionError for v0alpha1 conversion error and v1 spec', async () => {
      const mockDashboardWithError = {
        ...mockDashboardDto,
        spec: {
          // this is a v1 dashboard
          title: 'test-dashboard',
          panels: [],
        },
        status: {
          conversion: {
            failed: true,
            error: 'backend conversion not yet implemented',
            storedVersion: 'v0alpha1',
          },
        },
      };

      mockGet.mockResolvedValueOnce(mockDashboardWithError);

      const api = new K8sDashboardV2API();
      await expect(api.getDashboardDTO('test')).rejects.toThrow('backend conversion not yet implemented');
    });

    it('should throw DashboardVersionError for v1beta1 conversion error and v2 spec', async () => {
      const mockDashboardWithError = {
        ...mockDashboardDto,
        status: {
          conversion: {
            failed: true,
            error: 'backend conversion not yet implemented',
            storedVersion: 'v1beta1',
          },
        },
      };

      mockGet.mockResolvedValueOnce(mockDashboardWithError);

      const api = new K8sDashboardV2API();
      await expect(api.getDashboardDTO('test')).rejects.toThrow('backend conversion not yet implemented');
    });

    it('should throw DashboardVersionError for v1beta1 conversion error and v1 spec', async () => {
      const mockDashboardWithError = {
        ...mockDashboardDto,
        spec: {
          // this is a v1 dashboard
          title: 'test-dashboard',
          panels: [],
        },
        status: {
          conversion: {
            failed: true,
            error: 'backend conversion not yet implemented',
            storedVersion: 'v1beta1',
          },
        },
      };

      mockGet.mockResolvedValueOnce(mockDashboardWithError);

      const api = new K8sDashboardV2API();
      await expect(api.getDashboardDTO('test')).rejects.toThrow('backend conversion not yet implemented');
    });

    it('should not throw for other conversion errors', async () => {
      const mockDashboardWithError = {
        ...mockDashboardDto,
        status: {
          conversion: {
            failed: true,
            error: 'other-error',
            storedVersion: 'v2beta1',
          },
        },
      };

      mockGet.mockResolvedValueOnce(mockDashboardWithError);

      const api = new K8sDashboardV2API();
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

      const api = new K8sDashboardV2API();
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

      const api = new K8sDashboardV2API();
      const result = await api.listDashboardHistory('dash-uid');

      expect(result.items).toHaveLength(5);
      expect(mockGet).toHaveBeenCalledTimes(3);
      expect(result.metadata.continue).toBeUndefined();
    });
  });

  describe('getDeletedDashboard', () => {
    it('should query the recently-deleted listing by name and return the matching item', async () => {
      const deletedItem = { ...mockDashboardDto, metadata: { ...mockDashboardDto.metadata, name: 'deleted-dash-1' } };
      mockGet.mockResolvedValueOnce({ metadata: { resourceVersion: '1' }, items: [deletedItem] });

      const api = new K8sDashboardV2API();
      const result = await api.getDeletedDashboard('deleted-dash-1');

      expect(mockGet).toHaveBeenCalledWith(expect.stringContaining('/dashboards'), {
        labelSelector: 'grafana.app/get-trash=true',
        fieldSelector: 'metadata.name=deleted-dash-1',
      });
      expect(result).toBe(deletedItem);
    });

    it('should return undefined when the recently-deleted listing is empty', async () => {
      mockGet.mockResolvedValueOnce({ metadata: { resourceVersion: '1' }, items: [] });

      const api = new K8sDashboardV2API();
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

      const api = new K8sDashboardV2API();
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

      const api = new K8sDashboardV2API();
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
            spec: { ...defaultDashboardV2Spec(), title: 'Version 3' },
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
      mockPatch.mockResolvedValueOnce(mockDashboardDto);

      const api = new K8sDashboardV2API();
      await api.restoreDashboardVersion('dash-uid', 3);

      expect(mockPatch.mock.calls[0][1]).toEqual([
        { op: 'add', path: '/spec', value: { ...defaultDashboardV2Spec(), title: 'Version 3' } },
        {
          op: 'add',
          path: '/metadata/annotations/grafana.app~1message',
          value: 'Restored from version 3',
        },
        { op: 'add', path: '/metadata/annotations/grafana.app~1saved-from-ui', value: '10.0.0' },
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

      const api = new K8sDashboardV2API();
      const result = await api.restoreDashboard(dashboardToRestore);

      const payload = mockPost.mock.calls[0][1];
      expect(payload).not.toHaveProperty('apiVersion');
      expect(payload).not.toHaveProperty('kind');
      expect(payload).not.toHaveProperty('status');
      expect(payload.metadata.resourceVersion).toBe('');
      expect(payload).toHaveProperty('spec');
      expect(result.metadata.name).toBe('dash-uid');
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

      const api = new K8sDashboardV2API();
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
