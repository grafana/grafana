import { cleanup, screen, within } from '@testing-library/react';
import { HttpResponse, http } from 'msw';
import { render } from 'test/test-utils';

import { type DataSourceInstanceListItem } from '@grafana/data';
import { selectors } from '@grafana/e2e-selectors';
import { config, locationService, reportInteraction, useDataSourceInstanceList } from '@grafana/runtime';
import { PROVISIONING_API_BASE as PROVISIONING_BASE } from '@grafana/test-utils/handlers';
import server from '@grafana/test-utils/server';
import { customCreateFolderHandler, folderHandlers, setTestFlags } from '@grafana/test-utils/unstable';
import { type Folder } from 'app/api/clients/folder/v1beta1';
import { type RepositoryView } from 'app/api/clients/provisioning/v0alpha1';
import { AppNotificationList } from 'app/core/components/AppNotifications/AppNotificationList';
import { contextSrv } from 'app/core/services/context_srv';
import { AnnoKeyFolder, ManagerKind } from 'app/features/apiserver/types';
import { setMobileViewport } from 'app/features/dashboard-scene/utils/mobileViewportTestUtils';
import { getDashboardTemplatesTab } from 'app/features/dashboard/dashgrid/DashboardLibrary/enterprise-components/DashboardTemplatesTabExtension';
import { setupProvisioningMswServer } from 'app/features/provisioning/mocks/server';
import { AccessControlAction } from 'app/types/accessControl';
import { type FolderDTO } from 'app/types/folders';

import { mockFolderDTO } from '../fixtures/folder.fixture';

import CreateNewButton from './CreateNewButton';

setupProvisioningMswServer();

jest.mock(
  'app/features/dashboard/dashgrid/DashboardLibrary/enterprise-components/DashboardTemplatesTabExtension',
  () => ({
    getDashboardTemplatesTab: jest.fn(() => null),
  })
);

const mockGetDashboardTemplatesTab = jest.mocked(getDashboardTemplatesTab);

const defaultTestDataSource = {
  name: 'Test Data Source',
  uid: 'test-data-source-uid',
  type: 'grafana-testdata-datasource',
} as DataSourceInstanceListItem;

jest.mock('@grafana/runtime', () => ({
  ...jest.requireActual('@grafana/runtime'),
  useDataSourceInstanceList: jest.fn(() => ({ isLoading: false, items: [] })),
  reportInteraction: jest.fn(),
}));

const mockUseDataSourceInstanceList = jest.mocked(useDataSourceInstanceList);

const mockParentFolder = mockFolderDTO();

async function renderAndOpen(folder?: FolderDTO) {
  const { user } = render(
    <CreateNewButton canCreateDashboard canCreateFolder parentFolder={folder} isReadOnlyRepo={false} />
  );
  const newButton = screen.getByText('New');
  await user.click(newButton);
}

describe('NewActionsButton', () => {
  it('should display the correct urls with a given parent folder', async () => {
    await renderAndOpen(mockParentFolder);

    expect(screen.getByRole('menuitem', { name: 'New dashboard' })).toHaveAttribute(
      'href',
      `/dashboard/new?folderUid=${mockParentFolder.uid}`
    );
    expect(screen.getByRole('menuitem', { name: 'Import dashboard' })).toHaveAttribute(
      'href',
      `/dashboard/import?folderUid=${mockParentFolder.uid}`
    );
  });

  it('should display urls without params when there is no parent folder', async () => {
    await renderAndOpen();

    expect(screen.getByRole('menuitem', { name: 'New dashboard' })).toHaveAttribute('href', '/dashboard/new');
    expect(screen.getByRole('menuitem', { name: 'Import dashboard' })).toHaveAttribute('href', '/dashboard/import');
  });

  it('clicking the "New folder" button opens the drawer', async () => {
    const { user } = render(
      <CreateNewButton canCreateDashboard canCreateFolder parentFolder={mockParentFolder} isReadOnlyRepo={false} />
    );

    const newButton = screen.getByText('New');
    await user.click(newButton);
    await user.click(screen.getByRole('menuitem', { name: 'New folder' }));

    const drawer = screen.getByRole('dialog', { name: 'New folder' });
    expect(drawer).toBeInTheDocument();
    expect(within(drawer).getByRole('heading', { name: 'New folder' })).toBeInTheDocument();
    expect(within(drawer).getByText(`Location: ${mockParentFolder.title}`)).toBeInTheDocument();
  });

  it('renders dashboard items under a Dashboard group', async () => {
    await renderAndOpen();

    const dashboardGroup = screen.getByRole('group', { name: 'Dashboard' });
    expect(within(dashboardGroup).getByRole('menuitem', { name: 'New dashboard' })).toBeInTheDocument();
    expect(within(dashboardGroup).getByRole('menuitem', { name: 'Import dashboard' })).toBeInTheDocument();
  });

  it('should only render dashboard items when folder creation is disabled', async () => {
    const { user } = render(<CreateNewButton canCreateDashboard canCreateFolder={false} isReadOnlyRepo={false} />);
    const newButton = screen.getByText('New');
    await user.click(newButton);

    expect(screen.getByRole('menuitem', { name: 'New dashboard' })).toBeInTheDocument();
    expect(screen.getByRole('menuitem', { name: 'Import dashboard' })).toBeInTheDocument();
    expect(screen.queryByRole('menuitem', { name: 'New folder' })).not.toBeInTheDocument();
  });

  it('should only render folder item when dashboard creation is disabled', async () => {
    const { user } = render(<CreateNewButton canCreateDashboard={false} canCreateFolder isReadOnlyRepo={false} />);
    const newButton = screen.getByText('New');
    await user.click(newButton);

    expect(screen.queryByRole('menuitem', { name: 'New dashboard' })).not.toBeInTheDocument();
    expect(screen.queryByRole('menuitem', { name: 'Import dashboard' })).not.toBeInTheDocument();
    expect(screen.getByRole('menuitem', { name: 'New folder' })).toBeInTheDocument();
  });

  it('should hide New dashboard but keep Import dashboard and New folder on mobile when mobileEditDeprecation is enabled', async () => {
    setTestFlags({ 'grafana.mobileEditDeprecation': true });
    setMobileViewport();
    const { user } = render(
      <CreateNewButton canCreateDashboard canCreateFolder parentFolder={mockParentFolder} isReadOnlyRepo={false} />
    );
    const newButton = screen.getByText('New');
    await user.click(newButton);

    expect(screen.queryByRole('menuitem', { name: 'New dashboard' })).not.toBeInTheDocument();
    expect(screen.getByRole('menuitem', { name: 'Import dashboard' })).toBeInTheDocument();
    expect(screen.getByRole('menuitem', { name: 'New folder' })).toBeInTheDocument();
    cleanup();
    setTestFlags({});
  });

  it('should show Import dashboard button when folder is provisioned', async () => {
    const provisionedFolder = mockFolderDTO(1, { managedBy: ManagerKind.Repo });
    await renderAndOpen(provisionedFolder);

    expect(screen.getByRole('menuitem', { name: 'New dashboard' })).toBeInTheDocument();
    expect(screen.getByRole('menuitem', { name: 'New folder' })).toBeInTheDocument();
    expect(screen.getByRole('menuitem', { name: 'Import dashboard' })).toBeInTheDocument();
  });

  it('should show Import dashboard button when folder is not provisioned', async () => {
    const regularFolder = mockFolderDTO(1, { managedBy: undefined });
    await renderAndOpen(regularFolder);

    expect(screen.getByRole('menuitem', { name: 'New dashboard' })).toBeInTheDocument();
    expect(screen.getByRole('menuitem', { name: 'New folder' })).toBeInTheDocument();
    expect(screen.getByRole('menuitem', { name: 'Import dashboard' })).toBeInTheDocument();
  });

  describe('creating a folder with Git Sync configured', () => {
    let originalProvisioning: boolean;

    beforeEach(() => {
      originalProvisioning = config.provisioningEnabled;
      config.provisioningEnabled = true;
      server.use(
        http.get(`${PROVISIONING_BASE}/settings`, () =>
          HttpResponse.json({
            items: [
              {
                name: 'folderless-repo',
                title: 'Folderless Repo',
                type: 'github',
                target: 'folderless',
                workflows: ['write', 'branch'],
              } satisfies RepositoryView,
            ],
          })
        )
      );
    });

    afterEach(() => {
      config.provisioningEnabled = originalProvisioning;
    });

    // The drawer body owns the Git/database choice, so every close path has to drop it. Held here it
    // would survive, and the next open would skip the choice.
    it('forgets the choice when the drawer is closed and reopened', async () => {
      const { user } = render(<CreateNewButton canCreateDashboard canCreateFolder isReadOnlyRepo={false} />);
      await user.click(screen.getByText('New'));
      await user.click(screen.getByRole('menuitem', { name: 'New folder' }));

      /** The Git form is the only one of the two with a commit comment field. */
      const findGitForm = () => screen.findByRole('textbox', { name: /comment/i });
      const queryDatabaseForm = () => screen.queryByTestId(selectors.pages.BrowseDashboards.NewFolderForm.form);

      await findGitForm();
      await user.click(screen.getByRole('button', { name: 'Create in Grafana database instead' }));
      expect(queryDatabaseForm()).toBeInTheDocument();

      await user.click(screen.getByRole('button', { name: 'Cancel' }));
      await user.click(screen.getByText('New'));
      await user.click(screen.getByRole('menuitem', { name: 'New folder' }));

      expect(await findGitForm()).toBeInTheDocument();
      expect(queryDatabaseForm()).not.toBeInTheDocument();
    });
  });

  describe('creating a folder in the database', () => {
    type CreateFolderRequest = Pick<Folder, 'metadata' | 'spec'>;

    const dialogQuery = { name: 'New folder' };
    let pushSpy: jest.SpyInstance;

    /** Answers creates with a known folder and records what was sent. */
    function mockFolderCreate() {
      const requests: CreateFolderRequest[] = [];
      server.use(
        http.post<{ namespace: string }, CreateFolderRequest>(folderHandlers.FOLDERS, async ({ request }) => {
          const body = await request.json();
          requests.push(body);
          return HttpResponse.json(
            folderHandlers.buildFolderResource({ uid: 'new-folder-uid', title: body.spec.title })
          );
        })
      );
      return requests;
    }

    async function createFolder(title: string, parentFolder?: FolderDTO) {
      // The toast list is mounted so the toasts are asserted the way the user sees them
      const { user } = render(
        <>
          <AppNotificationList />
          <CreateNewButton canCreateDashboard canCreateFolder parentFolder={parentFolder} isReadOnlyRepo={false} />
        </>
      );
      await user.click(screen.getByText('New'));
      await user.click(screen.getByRole('menuitem', { name: 'New folder' }));
      await user.type(await screen.findByTestId(selectors.pages.BrowseDashboards.NewFolderForm.nameInput), title);
      await user.click(screen.getByRole('button', { name: 'Create' }));
    }

    beforeEach(() => {
      jest.mocked(reportInteraction).mockClear();
      pushSpy = jest.spyOn(locationService, 'push').mockImplementation();
    });

    afterEach(() => {
      pushSpy.mockRestore();
    });

    it('creates the folder in the parent, tells the user, opens it and closes the drawer', async () => {
      const requests = mockFolderCreate();

      await createFolder('Team Alpha', mockParentFolder);

      expect(await screen.findByText('Folder created')).toBeInTheDocument();
      expect(requests.map((r) => r.spec.title)).toEqual(['Team Alpha']);
      expect(requests[0].metadata.annotations?.[AnnoKeyFolder]).toBe(mockParentFolder.uid);
      expect(pushSpy).toHaveBeenCalledWith('/dashboards/f/new-folder-uid/team-alpha');
      expect(screen.queryByRole('dialog', dialogQuery)).not.toBeInTheDocument();
    });

    it.each([
      { where: 'at the root', parentFolder: undefined, isSubfolder: false, depth: 0 },
      { where: 'in a top-level folder', parentFolder: mockParentFolder, isSubfolder: true, depth: 1 },
      {
        where: 'in a folder with two folders above it',
        parentFolder: mockFolderDTO(2, {
          parents: [
            { uid: 'grandparent', title: 'Grandparent', url: '/dashboards/f/grandparent' },
            { uid: 'parent', title: 'Parent', url: '/dashboards/f/parent' },
          ],
        }),
        isSubfolder: true,
        depth: 3,
      },
    ])('reports the creation $where as subfolder=$isSubfolder at depth $depth', async (row) => {
      mockFolderCreate();

      await createFolder('Team Alpha', row.parentFolder);

      await screen.findByText('Folder created');
      expect(reportInteraction).toHaveBeenCalledWith('grafana_manage_dashboards_folder_created', {
        is_subfolder: row.isSubfolder,
        folder_depth: row.depth,
      });
    });

    it('tells the user it failed, goes nowhere and closes the drawer when the create fails', async () => {
      server.use(customCreateFolderHandler(() => HttpResponse.json({ message: 'boom' }, { status: 500 })));

      await createFolder('Team Alpha', mockParentFolder);

      expect(await screen.findByText('Failed to create folder')).toBeInTheDocument();
      expect(screen.queryByText('Folder created')).not.toBeInTheDocument();
      expect(pushSpy).not.toHaveBeenCalled();
      expect(screen.queryByRole('dialog', dialogQuery)).not.toBeInTheDocument();
    });
  });

  describe('Dashboard from template button', () => {
    let originalPermissions: typeof contextSrv.user.permissions;

    beforeEach(() => {
      config.featureToggles.dashboardTemplates = true;
      // Reset to defaults: a test datasource is available, custom templates are off.
      mockUseDataSourceInstanceList.mockReturnValue({ isLoading: false, items: [defaultTestDataSource] });
      mockGetDashboardTemplatesTab.mockReturnValue(null);
      setTestFlags({ 'grafana.customDashboardTemplates': false });
      // Custom templates require dashboardtemplates:read; grant it by default (grafana-provisioned
      // templates don't depend on it).
      originalPermissions = contextSrv.user.permissions;
      contextSrv.user.permissions = { [AccessControlAction.DashboardTemplatesRead]: true };
    });

    afterEach(() => {
      contextSrv.user.permissions = originalPermissions;
    });

    it('should show a `Use template` button when the feature flag is enabled', async () => {
      await renderAndOpen();
      expect(screen.getByRole('menuitem', { name: 'Use template' })).toBeInTheDocument();
    });

    it('should not show a `Use template` button when neither templates feature is enabled', async () => {
      config.featureToggles.dashboardTemplates = false;
      mockUseDataSourceInstanceList.mockReturnValue({ isLoading: false, items: [] });
      await renderAndOpen();
      expect(screen.queryByRole('menuitem', { name: 'Use template' })).not.toBeInTheDocument();
    });

    it('should show a `Use template` button when only custom templates are enabled, even without a test datasource', async () => {
      config.featureToggles.dashboardTemplates = false;
      mockUseDataSourceInstanceList.mockReturnValue({ isLoading: false, items: [] });
      mockGetDashboardTemplatesTab.mockReturnValue(() => null);
      setTestFlags({ 'grafana.customDashboardTemplates': true });

      await renderAndOpen();
      expect(screen.getByRole('menuitem', { name: 'Use template' })).toBeInTheDocument();
    });

    it('should redirect the user to the dashboard from template page when the button is clicked', async () => {
      await renderAndOpen();
      const link = screen.getByRole('menuitem', { name: 'Use template' });
      expect(link).toHaveAttribute('href', '/dashboards?templateDashboards=true&source=createNewButton');
    });
  });
});
