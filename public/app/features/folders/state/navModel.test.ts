import { config } from '@grafana/runtime';
import { setTestFlags } from '@grafana/test-utils/unstable';
import { contextSrv } from 'app/core/services/context_srv';
import { ManagerKind } from 'app/features/apiserver/types';
import { AccessControlAction } from 'app/types/accessControl';
import { type FolderDTO } from 'app/types/folders';

import { buildNavModel, getAlertingTabID, getDashboardPreferencesTabID, getVariablesTabID } from './navModel';

const GLOBAL_DASHBOARD_VARIABLES_FLAG = 'grafana.dashboardGlobalVariables';
const DASHBOARD_PREFERENCES_FLAG = 'grafana.dashboardPreferences';

jest.mock('@grafana/runtime', () => ({
  ...jest.requireActual('@grafana/runtime'),
  config: {
    unifiedAlertingEnabled: true,
    featureToggles: {},
  },
}));

jest.mock('app/core/services/context_srv', () => ({
  contextSrv: {
    hasPermission: jest.fn(),
  },
}));

describe('buildNavModel', () => {
  const mockFolder: FolderDTO = {
    uid: 'test-folder-uid',
    title: 'Test Folder',
    url: '/dashboards/f/test-folder-uid',
    id: 1,
    created: '',
    createdBy: '',
    hasAcl: false,
    updated: '',
    updatedBy: '',
    canSave: true,
    canEdit: true,
    canAdmin: true,
    canDelete: true,
    version: 0,
  };

  beforeEach(() => {
    jest.clearAllMocks();
    (contextSrv.hasPermission as jest.Mock).mockReturnValue(true);
    config.unifiedAlertingEnabled = true;
    setTestFlags({ [GLOBAL_DASHBOARD_VARIABLES_FLAG]: false });
  });

  afterEach(() => {
    setTestFlags({});
  });

  describe('Alerts tab visibility', () => {
    it('should show Alerts tab for regular (non-managed) folders when user has permissions', () => {
      const navModel = buildNavModel(mockFolder);
      const alertingTab = navModel.children?.find((child) => child.id === getAlertingTabID(mockFolder.uid));

      expect(alertingTab).toBeDefined();
      expect(alertingTab?.text).toContain('Alert rules');
    });

    it('should hide Alerts tab for Git-synced folders', () => {
      const gitSyncedFolder: FolderDTO = {
        ...mockFolder,
        managedBy: ManagerKind.Repo,
      };

      const navModel = buildNavModel(gitSyncedFolder);
      const alertingTab = navModel.children?.find((child) => child.id === getAlertingTabID(mockFolder.uid));

      expect(alertingTab).toBeUndefined();
    });

    it('should hide Alerts tab when user lacks AlertingRuleRead permission', () => {
      (contextSrv.hasPermission as jest.Mock).mockReturnValue(false);

      const navModel = buildNavModel(mockFolder);
      const alertingTab = navModel.children?.find((child) => child.id === getAlertingTabID(mockFolder.uid));

      expect(alertingTab).toBeUndefined();
      expect(contextSrv.hasPermission).toHaveBeenCalledWith(AccessControlAction.AlertingRuleRead);
    });

    it('should hide Alerts tab when unified alerting is disabled', () => {
      config.unifiedAlertingEnabled = false;

      const navModel = buildNavModel(mockFolder);
      const alertingTab = navModel.children?.find((child) => child.id === getAlertingTabID(mockFolder.uid));

      expect(alertingTab).toBeUndefined();
    });

    it('should show Alerts tab for regular folders with all conditions met', () => {
      const navModel = buildNavModel(mockFolder);
      const alertingTab = navModel.children?.find((child) => child.id === getAlertingTabID(mockFolder.uid));

      expect(alertingTab).toBeDefined();
      expect(alertingTab?.icon).toBe('bell');
      expect(alertingTab?.url).toBe(`${mockFolder.url}/alerting`);
    });
  });

  describe('Variables tab visibility', () => {
    it('should hide Variables tab when grafana.dashboardGlobalVariables is off', () => {
      const navModel = buildNavModel(mockFolder);
      const variablesTab = navModel.children?.find((child) => child.id === getVariablesTabID(mockFolder.uid));

      expect(variablesTab).toBeUndefined();
    });

    it('should show Variables tab when grafana.dashboardGlobalVariables is on', () => {
      setTestFlags({ [GLOBAL_DASHBOARD_VARIABLES_FLAG]: true });

      const navModel = buildNavModel(mockFolder);
      const variablesTab = navModel.children?.find((child) => child.id === getVariablesTabID(mockFolder.uid));

      expect(variablesTab).toBeDefined();
      expect(variablesTab?.icon).toBe('gf-variable');
      expect(variablesTab?.url).toBe(`${mockFolder.url}/variables`);
    });

    it('should show the variables count on the Variables tab', () => {
      setTestFlags({ [GLOBAL_DASHBOARD_VARIABLES_FLAG]: true });

      const navModel = buildNavModel(mockFolder, undefined, { panels: 2, rules: 3, variables: 4 });
      const variablesTab = navModel.children?.find((child) => child.id === getVariablesTabID(mockFolder.uid));

      expect(variablesTab?.tabCounter).toBe(4);
    });

    it('should hide Variables tab for Git-synced folders even when the toggle is on', () => {
      setTestFlags({ [GLOBAL_DASHBOARD_VARIABLES_FLAG]: true });
      const gitSyncedFolder: FolderDTO = {
        ...mockFolder,
        managedBy: ManagerKind.Repo,
      };

      const navModel = buildNavModel(gitSyncedFolder);
      const variablesTab = navModel.children?.find((child) => child.id === getVariablesTabID(mockFolder.uid));

      expect(variablesTab).toBeUndefined();
    });
  });

  describe('Dashboard preferences tab visibility', () => {
    const findTab = (folder: FolderDTO) =>
      buildNavModel(folder).children?.find((child) => child.id === getDashboardPreferencesTabID(folder.uid));

    afterEach(() => {
      config.sharedWithMeFolderUID = undefined;
    });

    it('adds the Dashboard preferences tab with the flag on', () => {
      setTestFlags({ [DASHBOARD_PREFERENCES_FLAG]: true });

      const tab = findTab(mockFolder);

      expect(tab).toBeDefined();
      expect(tab?.icon).toBe('sliders-v-alt');
      expect(tab?.text).toBe('Dashboard preferences');
      expect(tab?.url).toBe(`${mockFolder.url}/dashboard-preferences`);
    });

    it('hides the tab with the flag off', () => {
      setTestFlags({ [DASHBOARD_PREFERENCES_FLAG]: false });

      expect(findTab(mockFolder)).toBeUndefined();
    });

    it('hides the tab on a Git Sync folder', () => {
      setTestFlags({ [DASHBOARD_PREFERENCES_FLAG]: true });

      expect(findTab({ ...mockFolder, managedBy: ManagerKind.Repo })).toBeUndefined();
    });

    it('hides the tab on the Shared with me folder', () => {
      setTestFlags({ [DASHBOARD_PREFERENCES_FLAG]: true });
      config.sharedWithMeFolderUID = mockFolder.uid;

      expect(findTab(mockFolder)).toBeUndefined();
    });

    it('hides the tab on the root folder', () => {
      setTestFlags({ [DASHBOARD_PREFERENCES_FLAG]: true });

      expect(findTab({ ...mockFolder, uid: 'general', title: 'Dashboards', url: '' })).toBeUndefined();
    });
  });
});
