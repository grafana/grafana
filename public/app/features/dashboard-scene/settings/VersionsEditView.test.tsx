import { render as RTLRender, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import * as React from 'react';
import { TestProvider } from 'test/helpers/TestProvider';

import { config } from '@grafana/runtime';
import { SceneTimeRange } from '@grafana/scenes';
import { AnnoKeyManagerKind, ManagerKind } from 'app/features/apiserver/types';
import { VERSIONS_FETCH_LIMIT } from 'app/features/dashboard/types/revisionModels';
import { type DashboardMeta } from 'app/types/dashboard';

import { DashboardScene } from '../scene/DashboardScene';
import { activateFullSceneTree } from '../utils/test-utils';

import { VersionsEditView } from './VersionsEditView';
import * as DashboardTemplateExtensionModule from './enterprise-components/DashboardTemplateExtension';

jest.mock('./enterprise-components/DashboardTemplateExtension', () =>
  makeSpyable('./enterprise-components/DashboardTemplateExtension')
);

function render(component: React.ReactNode) {
  return RTLRender(<TestProvider>{component}</TestProvider>);
}

const mockListDashboardHistory = jest.fn();

jest.mock('app/features/dashboard/api/dashboard_api', () => ({
  getDashboardAPI: () =>
    Promise.resolve({
      listDashboardHistory: mockListDashboardHistory,
    }),
}));

const mockUseGetDisplayMappingQuery = jest.fn();

jest.mock('app/api/clients/iam/v0alpha1', () => ({
  useGetDisplayMappingQuery: (...args: unknown[]) => mockUseGetDisplayMappingQuery(...args),
}));

describe('VersionsEditView', () => {
  describe('Dashboard versions state', () => {
    let dashboard: DashboardScene;
    let versionsView: VersionsEditView;
    const mockEvent = {
      preventDefault: jest.fn(),
      currentTarget: {
        checked: true,
      },
    } as unknown as React.FormEvent<HTMLInputElement>;

    beforeEach(async () => {
      mockListDashboardHistory.mockResolvedValue(getVersionsAsResourceList());

      const result = await buildTestScene();
      dashboard = result.dashboard;
      versionsView = result.versionsView;
    });

    afterEach(() => {
      jest.clearAllMocks();
    });

    it('should return the correct urlKey', () => {
      expect(versionsView.getUrlKey()).toBe('versions');
    });

    it('should return the dashboard', () => {
      expect(versionsView.getDashboard()).toBe(dashboard);
    });

    it('should return the decorated list of versions', () => {
      const versions = versionsView.versions;

      expect(versions).toHaveLength(3);
      expect(versions[0].createdDateString).toBe('2017-02-22 20:43:01');
      expect(versions[0].ageString).toBeDefined();
      expect(versions[1].createdDateString).toBe('2017-02-22 20:43:01');
      expect(versions[1].ageString).toBeDefined();
      expect(versions[2].createdDateString).toBe('2017-02-23 20:43:01');
      expect(versions[2].ageString).toBeDefined();
    });

    it('should set the state of a version as checked when onCheck is called', () => {
      versionsView.onCheck(mockEvent, 3);

      expect(versionsView.versions[0].checked).toBe(false);
      expect(versionsView.versions[1].checked).toBe(true);
      expect(versionsView.versions[2].checked).toBe(false);
    });

    it('should reset the state of all versions when reset is called', () => {
      versionsView.onCheck(mockEvent, 3);

      expect(versionsView.versions[1].checked).toBe(true);

      versionsView.reset();

      expect(versionsView.versions[0].checked).toBe(false);
      expect(versionsView.versions[1].checked).toBe(false);
      expect(versionsView.versions[2].checked).toBe(false);
    });

    it('should set the diffData from already-loaded versions', () => {
      versionsView.onCheck(mockEvent, 3);
      versionsView.onCheck(mockEvent, 4);

      // getDiff now uses already-loaded data, no API call needed
      versionsView.getDiff();

      // Data comes from the versions loaded by listDashboardHistory
      expect(versionsView.diffData).toEqual({
        lhs: { version: 3 },
        rhs: { version: 4 },
      });
      expect(versionsView.state.baseInfo).toHaveProperty('version', 3);
      expect(versionsView.state.newInfo).toHaveProperty('version', 4);
    });

    it('should set the isNewLatest flag if the new selected version is latest', () => {
      versionsView.onCheck(mockEvent, 4);
      versionsView.onCheck(mockEvent, 2);

      // getDiff now uses already-loaded data, no API call needed
      versionsView.getDiff();

      expect(versionsView.state.isNewLatest).toBe(true);
    });

    it('should correctly identify last page when partial page is returned without version 1', async () => {
      mockListDashboardHistory.mockResolvedValueOnce({
        metadata: { continue: '' },
        items: [createTestResource(4, '2017-02-22T17:43:01-08:00'), createTestResource(3, '2017-02-22T17:43:01-08:00')],
      });

      versionsView.reset();
      versionsView.fetchVersions();
      await new Promise(process.nextTick);

      expect(versionsView.versions.length).toBeLessThan(VERSIONS_FETCH_LIMIT);
      expect(versionsView.versions.find((rev) => rev.version === 1)).toBeUndefined();
    });

    it('should correctly identify last page when continueToken is empty', async () => {
      mockListDashboardHistory.mockResolvedValueOnce({
        metadata: { continue: '' },
        items: [createTestResource(4, '2017-02-22T17:43:01-08:00'), createTestResource(3, '2017-02-22T17:43:01-08:00')],
      });

      versionsView.reset();
      versionsView.fetchVersions();
      await new Promise(process.nextTick);

      expect(versionsView.versions.length).toBeLessThan(VERSIONS_FETCH_LIMIT);
      expect(versionsView.versions.find((rev) => rev.version === 1)).toBeUndefined();
      expect(versionsView.continueToken).toBe('');
    });
  });

  describe('Version history pagination', () => {
    const showMore = { name: 'Show more versions' };
    const versionCheckbox = (version: number) => ({ name: `Toggle selection of version ${version}` });

    type Page = Array<ReturnType<typeof createTestResource>>;

    async function renderHistory(pages: Page[]) {
      const user = userEvent.setup();
      mockUseGetDisplayMappingQuery.mockReturnValue({ data: { display: [] } });
      mockListDashboardHistory.mockImplementation(async (_, { continueToken }) => {
        const index = Number(continueToken ?? 0);
        return {
          metadata: { continue: index + 1 < pages.length ? String(index + 1) : '' },
          items: pages[index],
        };
      });
      const { versionsView } = await buildTestScene();
      render(<versionsView.Component model={versionsView} />);

      return user;
    }

    it('keeps only the newest row and its selection when a version repeats across pages', async () => {
      const latest = createTestResource(4, '2024-01-04T00:00:00Z');
      latest.metadata.annotations['grafana.app/message'] = 'Latest note';
      const earlier = createTestResource(4, '2024-01-04T00:00:00Z');
      const user = await renderHistory([
        [latest, earlier],
        [earlier, createTestResource(3, '2024-01-03T00:00:00Z')],
      ]);

      await user.click(await screen.findByRole('checkbox', versionCheckbox(4)));
      await user.click(screen.getByRole('button', showMore));

      expect(await screen.findByRole('checkbox', versionCheckbox(3))).not.toBeChecked();
      expect(screen.getByRole('checkbox', versionCheckbox(4))).toBeChecked();
      expect(screen.getByRole('cell', { name: 'Latest note' })).toBeInTheDocument();
    });

    it('keeps the save note of a version when a metadata-only write drops it', async () => {
      const withNote = (version: number, note: string) => {
        const resource = createTestResource(version, '2024-01-01T00:00:00Z');
        resource.metadata.annotations['grafana.app/message'] = note;
        return resource;
      };
      const user = await renderHistory([
        [withNote(4, ''), withNote(4, 'Note 4'), withNote(3, '')],
        [withNote(3, 'Note 3')],
        [withNote(2, 'Note 2')],
      ]);

      expect(await screen.findByRole('cell', { name: 'Note 4' })).toBeInTheDocument();
      await user.click(screen.getByRole('button', showMore));

      expect(await screen.findByRole('cell', { name: 'Note 3' })).toBeInTheDocument();
      expect(screen.getByRole('cell', { name: 'Note 2' })).toBeInTheDocument();
    });

    it('skips duplicate-only pages in one click and stops at the first page with a new version', async () => {
      const latest = createTestResource(4, '2024-01-04T00:00:00Z');
      const user = await renderHistory([
        [latest],
        [latest, latest],
        [createTestResource(3, '2024-01-03T00:00:00Z')],
        [createTestResource(2, '2024-01-02T00:00:00Z')],
      ]);

      await user.click(await screen.findByRole('button', showMore));

      expect(await screen.findByRole('checkbox', versionCheckbox(3))).toBeInTheDocument();
      expect(screen.queryByRole('checkbox', versionCheckbox(2))).not.toBeInTheDocument();
      expect(screen.getByRole('button', showMore)).toBeEnabled();
    });

    it('hides Show more after one click when all remaining pages contain only duplicates', async () => {
      const latest = createTestResource(4, '2024-01-04T00:00:00Z');
      const user = await renderHistory([[latest], [latest], [latest]]);

      await user.click(await screen.findByRole('checkbox', versionCheckbox(4)));
      await user.click(screen.getByRole('button', showMore));

      expect(screen.getByRole('checkbox', versionCheckbox(4))).toBeChecked();
      expect(screen.queryByRole('button', showMore)).not.toBeInTheDocument();
    });

    it('allows loading more versions after returning from Compare', async () => {
      const user = await renderHistory([
        [createTestResource(4, '2024-01-04T00:00:00Z'), createTestResource(3, '2024-01-03T00:00:00Z')],
        [createTestResource(2, '2024-01-02T00:00:00Z')],
      ]);

      await user.click(await screen.findByRole('checkbox', versionCheckbox(4)));
      await user.click(screen.getByRole('checkbox', versionCheckbox(3)));
      await user.click(screen.getByRole('button', { name: 'Compare versions' }));
      await user.click(screen.getByRole('button', { name: 'Reset version' }));
      await user.click(screen.getByRole('button', showMore));

      expect(await screen.findByRole('checkbox', versionCheckbox(2))).toBeInTheDocument();
      expect(screen.queryByRole('button', showMore)).not.toBeInTheDocument();
    });

    it('keeps versions newest first when a later page returns newer versions', async () => {
      const user = await renderHistory([
        [createTestResource(4, '2024-01-04T00:00:00Z'), createTestResource(1, '2024-01-01T00:00:00Z')],
        [createTestResource(3, '2024-01-03T00:00:00Z'), createTestResource(2, '2024-01-02T00:00:00Z')],
      ]);

      await user.click(await screen.findByRole('button', showMore));
      await screen.findByRole('checkbox', versionCheckbox(2));

      const rows = screen.getAllByRole('checkbox');
      [4, 3, 2, 1].forEach((version, index) => expect(rows[index]).toHaveAccessibleName(versionCheckbox(version).name));
    });
  });

  describe('Display name resolution', () => {
    beforeEach(() => {
      mockUseGetDisplayMappingQuery.mockReset();
    });

    afterEach(() => {
      jest.clearAllMocks();
    });

    it('should map display names by identity, not array index', async () => {
      mockListDashboardHistory.mockResolvedValue({
        metadata: { continue: '' },
        items: [
          createTestResource(2, '2024-01-02T00:00:00Z', 'user:uid-ryan'),
          createTestResource(1, '2024-01-01T00:00:00Z', 'user:uid-bhaskar'),
        ],
      });

      mockUseGetDisplayMappingQuery.mockReturnValue({
        data: {
          keys: ['user:uid-ryan', 'user:uid-bhaskar'],
          display: [
            { identity: { type: 'user', name: 'uid-bhaskar' }, displayName: 'Bhaskar Surroy' },
            { identity: { type: 'user', name: 'uid-ryan' }, displayName: 'Ryan Brown' },
          ],
        },
      });

      const { versionsView } = await buildTestScene();
      render(<versionsView.Component model={versionsView} />);

      expect(await screen.findByText('Ryan Brown')).toBeInTheDocument();
      expect(screen.getByText('Bhaskar Surroy')).toBeInTheDocument();

      const rows = screen.getAllByRole('row');
      // row 0 is the header; row 1 is version 2 (Ryan), row 2 is version 1 (Bhaskar)
      expect(rows[1]).toHaveTextContent('Ryan Brown');
      expect(rows[2]).toHaveTextContent('Bhaskar Surroy');
    });

    it('should use createdBy annotation as fallback for initial version without updatedBy', async () => {
      mockListDashboardHistory.mockResolvedValue({
        metadata: { continue: '' },
        items: [
          createTestResource(2, '2024-01-02T00:00:00Z', 'user:uid-editor'),
          createTestResourceWithCreatedByOnly(1, '2024-01-01T00:00:00Z', 'user:uid-creator'),
        ],
      });

      mockUseGetDisplayMappingQuery.mockReturnValue({
        data: {
          keys: ['user:uid-editor', 'user:uid-creator'],
          display: [
            { identity: { type: 'user', name: 'uid-creator' }, displayName: 'Creator User' },
            { identity: { type: 'user', name: 'uid-editor' }, displayName: 'Editor User' },
          ],
        },
      });

      const { versionsView } = await buildTestScene();
      render(<versionsView.Component model={versionsView} />);

      expect(await screen.findByText('Editor User')).toBeInTheDocument();
      expect(screen.getByText('Creator User')).toBeInTheDocument();

      const rows = screen.getAllByRole('row');
      expect(rows[1]).toHaveTextContent('Editor User');
      expect(rows[2]).toHaveTextContent('Creator User');
    });

    it('should fall back to raw key when user is not found in display data', async () => {
      mockListDashboardHistory.mockResolvedValue({
        metadata: { continue: '' },
        items: [createTestResource(1, '2024-01-01T00:00:00Z', 'user:uid-unknown')],
      });

      mockUseGetDisplayMappingQuery.mockReturnValue({
        data: { keys: ['user:uid-unknown'], display: [], invalidKeys: ['user:uid-unknown'] },
      });

      const { versionsView } = await buildTestScene();
      render(<versionsView.Component model={versionsView} />);

      expect(await screen.findByText('user:uid-unknown')).toBeInTheDocument();
    });

    it('should not crash when display is null', async () => {
      mockListDashboardHistory.mockResolvedValue({
        metadata: { continue: '' },
        items: [createTestResource(1, '2024-01-01T00:00:00Z', 'user:uid-unknown')],
      });

      mockUseGetDisplayMappingQuery.mockReturnValue({
        data: { keys: ['user:uid-unknown'], display: null, invalidKeys: ['user:uid-unknown'] },
      });

      const { versionsView } = await buildTestScene();
      render(<versionsView.Component model={versionsView} />);

      expect(await screen.findByText('user:uid-unknown')).toBeInTheDocument();
    });
  });

  describe('Provisioned dashboards', () => {
    beforeEach(() => {
      config.provisioningEnabled = true;
    });

    afterEach(() => {
      config.provisioningEnabled = false;
      jest.clearAllMocks();
    });

    it('does not fetch version history and shows the not-available alert', async () => {
      mockUseGetDisplayMappingQuery.mockReturnValue({ data: undefined });

      const { versionsView } = await buildTestScene({
        k8s: { annotations: { [AnnoKeyManagerKind]: ManagerKind.Repo } },
      });
      render(<versionsView.Component model={versionsView} />);

      expect(await screen.findByText(/Version history is not available/)).toBeInTheDocument();
      expect(mockListDashboardHistory).not.toHaveBeenCalled();
      expect(versionsView.versions).toHaveLength(0);
    });
  });

  describe('Template dashboards', () => {
    const mockListHistory = jest.fn();
    const mockRestore = jest.fn();
    const mockLoadTemplate = jest.fn();

    beforeEach(() => {
      mockListHistory.mockReset();
      mockRestore.mockReset();
      mockLoadTemplate.mockReset();
      mockListDashboardHistory.mockReset();
      jest.spyOn(DashboardTemplateExtensionModule, 'getDashboardTemplateExtension').mockReturnValue({
        loadTemplate: mockLoadTemplate,
        listHistory: mockListHistory,
        restore: mockRestore,
      });
    });

    afterEach(() => {
      jest.restoreAllMocks();
    });

    it('fetches history via the DashboardTemplateExtension and not the dashboard API', async () => {
      mockListHistory.mockResolvedValue({
        metadata: { continue: '' },
        items: [createTestResource(2, '2024-01-02T00:00:00Z')],
      });

      const { versionsView } = await buildTestScene({
        isDashboardTemplate: true,
        dashboardTemplateUid: 'tpl-1',
      });

      versionsView.reset();
      versionsView.fetchVersions();
      await new Promise(process.nextTick);

      expect(mockListHistory).toHaveBeenCalled();
      const [calledUid, calledOpts] = mockListHistory.mock.calls[0];
      expect(calledUid).toBe('tpl-1');
      expect(calledOpts).toMatchObject({ limit: VERSIONS_FETCH_LIMIT });
      expect(mockListDashboardHistory).not.toHaveBeenCalled();
    });

    it('extracts spec.dashboard into revision data so the version diff compares embedded dashboards', async () => {
      mockListHistory.mockResolvedValue({
        metadata: { continue: '' },
        items: [
          {
            apiVersion: 'v0alpha1',
            kind: 'DashboardTemplate',
            metadata: {
              name: 'tpl-1',
              generation: 7,
              creationTimestamp: '2024-01-02T00:00:00Z',
              annotations: {},
            },
            spec: {
              title: 'wrapper title — should be ignored',
              dashboard: { schemaVersion: 41, panels: [{ id: 1 }] },
            },
          },
        ],
      });

      const { versionsView } = await buildTestScene({
        isDashboardTemplate: true,
        dashboardTemplateUid: 'tpl-1',
      });

      versionsView.reset();
      versionsView.fetchVersions();
      await new Promise(process.nextTick);

      expect(versionsView.versions).toHaveLength(1);
      expect(versionsView.versions[0].data).toEqual({ schemaVersion: 41, panels: [{ id: 1 }] });
    });

    it('is a no-op when neither uid nor dashboardTemplateUid is set', async () => {
      const versionsView = new VersionsEditView({});
      const dashboard = new DashboardScene({
        $timeRange: new SceneTimeRange({}),
        uid: '',
        meta: { canEdit: true, isDashboardTemplate: true },
        editview: versionsView,
      });
      activateFullSceneTree(dashboard);
      await new Promise((r) => setTimeout(r, 1));
      dashboard.onEnterEditMode();
      versionsView.activate();

      versionsView.reset();
      versionsView.fetchVersions();
      await new Promise(process.nextTick);

      expect(mockListHistory).not.toHaveBeenCalled();
      expect(mockListDashboardHistory).not.toHaveBeenCalled();
    });
  });
});

function createTestResource(version: number, created: string, updatedBy = 'admin') {
  return {
    apiVersion: 'v1beta1',
    kind: 'Dashboard',
    metadata: {
      name: '_U4zObQMz',
      generation: version,
      creationTimestamp: created,
      annotations: {
        'grafana.app/updatedBy': updatedBy,
        'grafana.app/message': '',
      },
    },
    spec: { version },
  };
}

function createTestResourceWithCreatedByOnly(version: number, created: string, createdBy: string) {
  return {
    apiVersion: 'v1beta1',
    kind: 'Dashboard',
    metadata: {
      name: '_U4zObQMz',
      generation: version,
      creationTimestamp: created,
      annotations: {
        'grafana.app/createdBy': createdBy,
        'grafana.app/message': '',
      },
    },
    spec: { version },
  };
}

function getVersionsAsResourceList() {
  return {
    metadata: { continue: '' },
    items: [
      createTestResource(4, '2017-02-22T17:43:01-08:00'),
      createTestResource(3, '2017-02-22T17:43:01-08:00'),
      createTestResource(2, '2017-02-23T17:43:01-08:00'),
    ],
  };
}

async function buildTestScene(metaOverrides: Partial<DashboardMeta> = {}) {
  const versionsView = new VersionsEditView({});
  const dashboard = new DashboardScene({
    $timeRange: new SceneTimeRange({}),
    title: 'hello',
    uid: 'dash-1',
    version: 4,
    meta: {
      canEdit: true,
      ...metaOverrides,
    },
    editview: versionsView,
  });

  activateFullSceneTree(dashboard);

  await new Promise((r) => setTimeout(r, 1));

  dashboard.onEnterEditMode();
  versionsView.activate();

  return { dashboard, versionsView };
}
