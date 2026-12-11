import {
  type Spec as DashboardV2Spec,
  defaultSpec as defaultDashboardV2Spec,
} from '@grafana/schema/apis/dashboard.grafana.app/v2';
import { setTestFlags } from '@grafana/test-utils/unstable';
import { AnnoKeyFolder, AnnoKeyFolderTitle } from 'app/features/apiserver/types';
import { setDashboardAPI } from 'app/features/dashboard/api/dashboard_api';
import { type DashboardWithAccessInfo } from 'app/features/dashboard/api/types';
import { type DashboardDTO } from 'app/types/dashboard';

import { validateUid } from './validation';

const legacyDashboard: DashboardDTO = {
  dashboard: {
    title: 'Legacy Dashboard',
    schemaVersion: 16,
    uid: 'dashboard-uid',
  },
  meta: {
    folderTitle: 'Folder title',
    folderUid: 'folder-uid',
  },
};

const v2Dashboard: DashboardWithAccessInfo<DashboardV2Spec> = {
  kind: 'DashboardWithAccessInfo',
  apiVersion: 'v2beta1',
  metadata: {
    creationTimestamp: '2021-09-29T14:00:00Z',
    name: 'dashboard-uid',
    resourceVersion: '1',
    annotations: {
      [AnnoKeyFolder]: 'folder-uid',
      [AnnoKeyFolderTitle]: 'folder-title',
    },
  },
  access: {},
  spec: {
    ...defaultDashboardV2Spec(),
    title: 'V2 Dashboard',
  },
};

describe('validateUid', () => {
  const getUnifiedDashboardDTO = jest.fn().mockResolvedValue(legacyDashboard);
  const getV2DashboardDTO = jest.fn().mockResolvedValue(v2Dashboard);

  beforeAll(() => {
    setDashboardAPI({
      unified: {
        getDashboardDTO: getUnifiedDashboardDTO,
        deleteDashboard: jest.fn(),
        saveDashboard: jest.fn(),
        getDeletedDashboard: jest.fn(),
        restoreDashboard: jest.fn(),
        getDashboard: jest.fn(),
        listDashboardHistory: jest.fn(),
        getDashboardHistoryVersions: jest.fn(),
        restoreDashboardVersion: jest.fn(),
      },
      v2: {
        getDashboardDTO: getV2DashboardDTO,
        deleteDashboard: jest.fn(),
        saveDashboard: jest.fn(),
        getDeletedDashboard: jest.fn(),
        restoreDashboard: jest.fn(),
        getDashboard: jest.fn(),
        listDashboardHistory: jest.fn(),
        getDashboardHistoryVersions: jest.fn(),
        restoreDashboardVersion: jest.fn(),
      },
    });
  });
  it('should not fetch the dashboard when the uid is empty', async () => {
    getUnifiedDashboardDTO.mockClear();
    getV2DashboardDTO.mockClear();
    await expect(validateUid('')).resolves.toBe(true);
    expect(getUnifiedDashboardDTO).not.toHaveBeenCalled();
    expect(getV2DashboardDTO).not.toHaveBeenCalled();
  });

  describe('Dashboards API v1', () => {
    beforeEach(() => {
      // validateUid calls getDashboardAPI() with no format, so the flag selects the unified mock.
      setTestFlags({ dashboardNewLayouts: false });
    });

    afterEach(() => {
      setTestFlags({});
    });

    it('should return a message with the existing dashboard title and folder title', async () => {
      const result = await validateUid('dashboard-uid');
      expect(result).toBe(`Dashboard named 'Legacy Dashboard' in folder 'Folder title' has the same UID`);
    });
  });
});
